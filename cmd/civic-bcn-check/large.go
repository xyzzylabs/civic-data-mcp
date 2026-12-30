package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
)

const maxPackage = 192 << 20
const maxPackageBytes = 320 << 20

// One HTTP entity per attempt. Grow the backing file only as far as
// the SQLite reader asks, including when a server ignores Range.
type spool struct {
	f             *os.File
	body          io.Reader
	size, written int64
	err           error
}

func (p *spool) ReadAt(buf []byte, off int64) (int, error) {
	if off < 0 || off > p.size-int64(len(buf)) {
		return 0, io.ErrUnexpectedEOF
	}
	if p.err != nil {
		return 0, p.err
	}
	if need := off + int64(len(buf)) - p.written; need > 0 {
		n, err := io.CopyN(p.f, p.body, need)
		p.written += n
		if err != nil {
			p.err = err
			return 0, err
		}
	}
	return p.f.ReadAt(buf, off)
}

func verifyBytes(f *os.File, n int64, want string) bool {
	h := sha256.New()
	got, err := io.Copy(h, io.NewSectionReader(f, 0, n))
	return err == nil && got == n && fmt.Sprintf("%x", h.Sum(nil)) == want
}

func (s *session) streamPackage(file string, first receipt, total int64) (receipt, error) {
	if s.client == nil {
		return receipt{}, missing
	}
	if total <= 0 || total > maxPackage || total >= maxPackageBytes-s.packageBytes || s.packageCalls >= 12 {
		return receipt{}, fmt.Errorf("GeoPackage read limit reached")
	}
	if err := s.ready(); err != nil {
		return receipt{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", first.URL, nil)
	if err != nil {
		return receipt{}, invalid
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", userAgent)
	s.packageCalls++
	r, resp := s.request(req)
	if resp == nil {
		return r, nil
	}
	defer resp.Body.Close()
	switch r.Status {
	case 429, 503:
		r.Problem = "cooldown"
		s.backoff(resp.Header.Get("Retry-After"), time.Now())
		return r, nil
	case 200:
		cr := resp.Header.Get("Content-Range")
		if !validEncoding(resp.Header.Get("Content-Encoding")) || (cr != "" && cr != fullRange(total)) || (resp.ContentLength != total && resp.ContentLength != -1) || (resp.ContentLength == -1 && cr == "") {
			r.Problem = "invalid_response"
			return r, nil
		}
		r.Range = cr
	case 206:
		r.Problem = "invalid_response"
		return r, nil
	default:
		r.Problem = "http"
		if isRedirect(r.Status) {
			r.Problem = "redirect_blocked"
		}
		return r, nil
	}
	f, err := os.CreateTemp(s.dir, ".gpkg-")
	if err != nil {
		return receipt{}, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	p := &spool{f: f, body: io.TeeReader(resp.Body, h), size: total}
	defer func() { s.packageBytes += p.written }()
	// Check the earlier prefix before allowing any deeper read. Never
	// substitute those bytes into this response or reuse a different revision.
	if _, e := p.ReadAt(make([]byte, first.Bytes), 0); e == nil && fmt.Sprintf("%x", h.Sum(nil)) == first.SHA {
		fileprobe.GeoPackageReader(p, total)
	}
	if p.err != nil {
		r.Range = ""
		r.Problem = "read"
		return r, nil
	}
	if p.written == total && resp.ContentLength == -1 {
		if n, e := io.CopyN(io.Discard, resp.Body, 1); n != 0 || e != io.EOF {
			s.packageBytes += n
			r.Range = ""
			r.Problem = "invalid_response"
			return r, nil
		}
	}
	r.SHA = fmt.Sprintf("%x", h.Sum(nil))
	r.Bytes = int(p.written)
	r.Complete = p.written == total
	if err = f.Close(); err != nil {
		return receipt{}, err
	}
	return r, os.Rename(f.Name(), file+".bin")
}

func fullRange(size int64) string { return fmt.Sprintf("bytes 0-%d/%d", size-1, size) }

func (s *session) largeSample(first receipt, id string, total int64) (attempt, error) {
	a := attempt{ID: id, Format: "gpkg", Via: "stream", Level: "review"}
	file := filepath.Join(s.dir, "package-"+id)
	meta, err := bounded(file+".json", 8192)
	if os.IsNotExist(err) {
		r, e := s.streamPackage(file, first, total)
		if e != nil {
			return a, e
		}
		meta, _ = json.Marshal(r)
		err = save(file+".json", append(meta, '\n'))
	}
	var rec receipt
	if err != nil || !jsoncheck.UniqueJSON(meta) || json.Unmarshal(meta, &rec) != nil || rec.URL != first.URL || rec.Alias != "" {
		return a, invalid
	}
	if _, err = time.Parse(time.RFC3339Nano, rec.At); err != nil {
		return a, invalid
	}
	a.Receipts = []receipt{rec}
	if rec.SHA == "" {
		if !validProblem(rec) || rec.Bytes != 0 || rec.Complete || rec.Range != "" {
			return a, invalid
		}
		a.Reason = rec.Problem
		return a, nil
	}
	n := int64(rec.Bytes)
	if rec.Status != 200 || rec.Problem != "" || rec.Bytes < first.Bytes || n > total || rec.Complete != (n == total) || (rec.Range != "" && rec.Range != fullRange(total)) {
		return a, invalid
	}
	f, err := os.Open(file + ".bin")
	if err != nil {
		return a, invalid
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != n || !verifyBytes(f, n, rec.SHA) {
		return a, invalid
	}
	if !verifyBytes(f, int64(first.Bytes), first.SHA) {
		a.Reason = "prefix_changed"
		return a, nil
	}
	a.Level, a.Observed, a.Reason = fileprobe.GeoPackageReader(f, total)
	if a.Reason == "geopackage_tile" {
		a.Level = "tile"
	}
	return a, nil
}

func (s *session) checkPackage(row *observation, d dataset) error {
	for _, a := range row.Attempts {
		if a.ID != row.Selected || a.Format != "gpkg" || a.Reason != "geopackage_page_unavailable" || len(a.Receipts) != 1 {
			continue
		}
		first := a.Receipts[0]
		for _, r := range d.Resources {
			if r.ID != a.ID || !public(r) || !strings.EqualFold(r.Format, "gpkg") || r.URL != first.URL || first.Complete || first.Bytes != 512<<10 || size(r) <= extendedLimit || size(r) > maxPackage {
				continue
			}
			// A tile or feature can already be present in the pinned prefix.
			// Try the extended parser before paying for another response.
			f, err := os.Open(filepath.Join(s.dir, "file-"+r.ID+".bin"))
			if err != nil {
				return invalid
			}
			level, n, why := fileprobe.GeoPackageReader(f, size(r))
			f.Close()
			if level == "review" {
				continue
			}
			if n > 0 {
				if why == "geopackage_tile" {
					level = "tile"
				}
				row.Level = level
				row.Attempts = append(row.Attempts, attempt{ID: r.ID, Format: "gpkg", Via: "pages", Level: level, Reason: why, Observed: n, Receipts: []receipt{first}})
				return nil
			}
			sample, err := s.largeSample(first, r.ID, size(r))
			if err != nil {
				return err
			}
			row.Attempts = append(row.Attempts, sample)
			if sample.Observed > 0 {
				row.Level = sample.Level
			}
			return nil
		}
	}
	return nil
}

func localPackage(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return invalid
	}
	level, n, why := fileprobe.GeoPackageReader(f, st.Size())
	if why == "geopackage_tile" {
		level = "tile"
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Schema   string `json:"schema"`
		Level    string `json:"level"`
		Observed int    `json:"observed"`
		Reason   string `json:"reason"`
	}{"gpkg-sample/v1", level, n, why})
}
