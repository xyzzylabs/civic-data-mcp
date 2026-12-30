package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
)

const interval = 2150 * time.Millisecond
const prefix = 128 << 10
const maxRequests = 1500

type receipt struct {
	URL      string `json:"url"`
	At       string `json:"requested_at"`
	Status   int    `json:"status"`
	Bytes    int    `json:"bytes"`
	SHA      string `json:"sha256"`
	Complete bool   `json:"complete"`
	Problem  string `json:"problem,omitempty"`
	Range    string `json:"content_range,omitempty"`
	Alias    string `json:"static_alias,omitempty"`
}
type session struct {
	extended, carto, large, services bool
	packageBytes                     int64
	packageCalls                     int
	dir                              string
	client                           *http.Client // nil during offline verification
	next                             time.Time
	limits, calls, failures          int
	bytesRead                        int
}

var invalid = errors.New("invalid or inconsistent local evidence")
var missing = errors.New("missing receipt")

// Static redirects are limited to a named file on the same host.
// A redirect target rejected here must never be logged or persisted.
func staticFile(r resource, raw string) string {
	if !public(r) || len(raw) > 2048 || strings.ContainsAny(raw, "?#\\") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Scheme != "https" || u.Host != "opendata-ajuntament.barcelona.cat" || u.RawPath != "" || u.String() != raw || u.Path != path.Clean(u.Path) || strings.ContainsAny(u.Path, "%\\?#\x00\r\n") || path.Base(u.Path) != r.Name {
		return ""
	}
	ext := strings.ToLower(r.Format)
	if ext == "application/x-7z-compressed" {
		ext = "7z"
	}
	for _, p := range []string{"/resources/bcn/", "/resources/sedac/", "/resources/auto/trimestral/"} {
		if strings.HasPrefix(u.Path, p) && strings.EqualFold(path.Ext(r.Name), "."+ext) {
			return raw
		}
	}
	return ""
}

// CartoBCN is a separate, opt-in public product endpoint. Only a
// municipal SHP redirect can name a product. Never derive one from input.
var product = regexp.MustCompile(`^https://w20\.bcn\.cat/CartoBCN/getFile\.ashx\?prod=[0-9]{1,6}\.BARCELONA\.[0-9]{1,3}$`)

func (s *session) alias(r resource, raw string) string {
	if s.carto && public(r) && strings.EqualFold(r.Format, "shp") && strings.EqualFold(path.Ext(r.Name), ".shp") && product.MatchString(raw) {
		return raw
	}
	return staticFile(r, raw)
}

func (s *session) backoff(h string, now time.Time) {
	s.limits++
	s.next = now.Add(20 * time.Second)
	t, err := http.ParseTime(h)
	if n, e := strconv.ParseUint(h, 10, 32); e == nil {
		t = now.Add(time.Duration(n) * time.Second)
	} else if err != nil && h != "" {
		s.limits = 2
	}
	if t.After(s.next) {
		s.next = t
	}
}

// A partial response must start at zero and end at the requested bound
// or exact EOF. A 200 instead of 206 is still capped locally.
func whole(status int, contentRange string, n, limit int) (bool, bool) {
	if status == 200 {
		// Some CKAN downloads describe the entire entity with a redundant
		// Content-Range, even when they ignore the requested range.
		if contentRange != "" {
			_, totalText, ok := strings.Cut(contentRange, "/")
			total, e := strconv.ParseInt(totalText, 10, 64)
			if !ok || e != nil || total <= 0 || contentRange != fmt.Sprintf("bytes 0-%d/%d", total-1, total) || int64(n) != min(total, int64(limit)+1) {
				return false, false
			}
		}
		return n <= limit, true
	}
	if status != 206 || n < 1 || n > limit {
		return false, false
	}
	rest, ok := strings.CutPrefix(contentRange, fmt.Sprintf("bytes 0-%d/", n-1))
	total, e := strconv.ParseInt(rest, 10, 64)
	if !ok || e != nil || strconv.FormatInt(total, 10) != rest || total < int64(n) || n != limit && total != int64(n) {
		return false, false
	}
	return total == int64(n), true
}

const userAgent = "civic-data-mcp/0.57.0 bounded public availability check"

func (s *session) ready() error {
	if s.client == nil {
		return missing
	}
	if s.limits >= 2 || s.failures >= 3 || s.calls >= maxRequests || time.Until(s.next) > 2*time.Minute {
		return errors.New("publisher or request limit reached")
	}
	time.Sleep(time.Until(s.next))
	return nil
}

func (s *session) request(req *http.Request) (receipt, *http.Response) {
	now := time.Now().UTC()
	s.next = now.Add(interval)
	s.calls++
	r := receipt{URL: req.URL.String(), At: now.Format(time.RFC3339Nano)}
	resp, err := s.client.Do(req)
	if err != nil {
		s.failures++
		r.Problem = "transport"
		return r, nil
	}
	s.failures = 0
	r.Status = resp.StatusCode
	return r, resp
}

func (s *session) fetch(address string, limit int, first resource) (receipt, []byte, error) {
	if s.bytesRead+limit+1 > 96<<20 {
		return receipt{}, nil, errors.New("response byte limit reached")
	}
	if err := s.ready(); err != nil {
		return receipt{}, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return receipt{}, nil, invalid
	}
	req.Header.Set("Accept-Encoding", "identity")
	if limit >= prefix && !strings.HasPrefix(address, base+"/api/") && (strings.HasPrefix(address, "https://opendata-ajuntament.barcelona.cat/") || product.MatchString(address)) {
		req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", limit-1))
	}
	req.Header.Set("User-Agent", userAgent)
	r, resp := s.request(req)
	if resp == nil {
		return r, nil, nil
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200, 206:
		b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
		s.bytesRead += len(b)
		if err != nil {
			r.Problem = "read"
			break
		}
		complete, ok := whole(r.Status, resp.Header.Get("Content-Range"), len(b), limit)
		if !ok || resp.StatusCode == 206 && limit < prefix || !validEncoding(resp.Header.Get("Content-Encoding")) {
			r.Problem = "invalid_response"
			break
		}
		r.Range = resp.Header.Get("Content-Range")
		r.Complete = complete
		b = b[:min(limit, len(b))]
		r.Bytes = len(b)
		r.SHA = digest(b)
		return r, b, nil
	case 301, 302, 303, 307, 308:
		r.Alias = s.alias(first, resp.Header.Get("Location"))
		if r.Alias == "" {
			r.Problem = "redirect_blocked"
		}
	case 429, 503:
		r.Problem = "cooldown"
		s.backoff(resp.Header.Get("Retry-After"), time.Now())
	default:
		r.Problem = "http"
	}
	return r, nil, nil
}
func isRedirect(status int) bool {
	switch status {
	case 301, 302, 303, 307, 308:
		return true
	}
	return false
}
func validProblem(r receipt) bool {
	switch r.Problem {
	case "read", "invalid_response":
		return r.Status == 200 || r.Status == 206
	case "transport":
		return r.Status == 0
	case "http":
		return r.Status >= 100 && r.Status <= 599 && r.Status != 200 && r.Status != 206 && r.Status != 429 && r.Status != 503 && !isRedirect(r.Status)
	case "redirect_blocked":
		return isRedirect(r.Status)
	case "cooldown":
		return r.Status == 429 || r.Status == 503
	}
	return false
}

func validEncoding(v string) bool { return v == "" || strings.EqualFold(v, "identity") }

// Resuming a run must not silently mix two catalogue or cohort versions.
func (s *session) pin(raw, old []byte) error {
	path := filepath.Join(s.dir, "inputs.sha256")
	want := digest(raw) + "  catalog\n" + digest(old) + "  replay\n"
	b, err := bounded(path, 256)
	if os.IsNotExist(err) && s.client != nil {
		files, err := os.ReadDir(s.dir)
		if err != nil || len(files) != 0 {
			return invalid
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = f.WriteString(want)
		if closeErr := f.Close(); e == nil {
			e = closeErr
		}
		return e
	}
	if err != nil || string(b) != want {
		return invalid
	}
	return nil
}
func bounded(file string, n int) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(n)+1))
	if err != nil || len(b) > n {
		return nil, invalid
	}
	return b, nil
}
func save(file string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(file), ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, err := f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}

func (s *session) get(key, address string, limit int, first resource) (receipt, []byte, error) {
	file := filepath.Join(s.dir, key)
	meta, err := bounded(file+".json", 8192)
	if os.IsNotExist(err) {
		r, b, err := s.fetch(address, limit, first)
		if err != nil {
			return r, nil, err
		}
		if r.SHA != "" {
			if err = save(file+".bin", b); err != nil {
				return r, nil, err
			}
		}
		raw, _ := json.Marshal(r)
		return r, b, save(file+".json", append(raw, '\n'))
	}
	var r receipt
	if err != nil || !jsoncheck.UniqueJSON(meta) || json.Unmarshal(meta, &r) != nil || r.URL != address {
		return r, nil, invalid
	}
	if _, err = time.Parse(time.RFC3339Nano, r.At); err != nil {
		return r, nil, invalid
	}
	if r.SHA == "" {
		if r.Bytes != 0 || r.Complete || r.Range != "" {
			return r, nil, invalid
		}
		if r.Alias != "" {
			if !isRedirect(r.Status) || r.Problem != "" || s.alias(first, r.Alias) != r.Alias {
				return r, nil, invalid
			}
		} else if !validProblem(r) {
			return r, nil, invalid
		}
		return r, nil, nil
	}
	b, e := bounded(file+".bin", limit)
	if e != nil || r.Problem != "" || r.Alias != "" || len(b) != r.Bytes || digest(b) != r.SHA {
		return r, nil, invalid
	}
	read := len(b)
	if r.Status == 200 && !r.Complete && r.Bytes == limit {
		read++
	}
	if full, ok := whole(r.Status, r.Range, read, limit); !ok || full != r.Complete || r.Status == 206 && limit < prefix {
		return r, nil, invalid
	}
	return r, b, nil
}
