// Package press stores private, immutable newspaper text editions. A source
// digest identifies the operator's input, a capture ID pins the resulting text
// and its provenance. Search never executes a converter or fetches a URL.
package press

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	folder    = "newspaper-text"
	version   = "newspaper-text/v1"
	maxSource = 32 << 20
	maxText   = 4 << 20
	maxPage   = 512 << 10
	maxFile   = 8 << 20
	maxScan   = 64 << 20
)

func fail(code, msg string) error { return &snapshot.Error{Code: code, Message: msg} }
func invalid(msg string) error    { return fail("invalid_request", msg) }
func budget(msg string) error     { return fail("budget_exceeded", msg) }
func day(v string) bool           { d, err := time.Parse(time.DateOnly, v); return err == nil && d.Year() > 0 }
func label(s string, n int) bool {
	return s != "" && len(s) <= n && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

type Source struct {
	Newspaper  string `json:"newspaper"`
	IssueDate  string `json:"issue_date"`
	Edition    string `json:"edition,omitempty"`
	SourceURL  string `json:"source_url"`
	RecordURL  string `json:"record_url,omitempty"`
	AccessDate string `json:"access_date"`
	SHA256     string `json:"sha256"`
	Rights     string `json:"rights,omitempty"`
}

var publicParameter = regexp.MustCompile("^[0-9]{1,14}$")

func validLocation(u *url.URL) bool {
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !strings.Contains(h, ".") || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || u.Port() != "" || u.Fragment != "" {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return false
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for k, vals := range params {
		if !slices.Contains([]string{"id", "idNumero", "path", "page", "sp", "p"}, k) || len(vals) != 1 || !publicParameter.MatchString(vals[0]) {
			return false
		}
	}
	return true
}

func (s Source) validate() error {
	if !label(s.Newspaper, 240) || !day(s.IssueDate) || !day(s.AccessDate) || s.IssueDate > s.AccessDate || !snapshot.DigestPattern.MatchString(s.SHA256) || s.Edition != "" && !label(s.Edition, 120) || s.Rights != "" && !label(s.Rights, 512) {
		return invalid("expected newspaper, issue_date, access_date and lowercase source sha256")
	}
	for _, v := range []string{s.SourceURL, s.RecordURL} {
		if v == "" && s.SourceURL != "" {
			continue
		}
		u, err := url.Parse(v)
		if !label(v, 2048) || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || !validLocation(u) {
			return invalid("expected public HTTPS source_url and optional record_url without secrets, fragments or unreviewed parameters")
		}
	}
	return nil
}

type Page struct {
	Number int    `json:"page"`
	Text   string `json:"text"`
}
type edition struct {
	Schema    string `json:"schema"`
	Source    Source `json:"source"`
	Origin    string `json:"origin"`
	Engine    string `json:"engine"`
	Version   string `json:"engine_version"`
	Language  string `json:"language,omitempty"`
	FirstPage int    `json:"first_page"`
	Bytes     int    `json:"source_bytes"`
	Pages     []Page `json:"pages"`
}
type Receipt struct {
	CaptureID  string `json:"capture_id"`
	Source     Source `json:"source"`
	Origin     string `json:"origin"`
	Engine     string `json:"engine"`
	Version    string `json:"engine_version"`
	Language   string `json:"language,omitempty"`
	FirstPage  int    `json:"first_page"`
	Bytes      int    `json:"source_bytes"`
	Pages      int    `json:"pages"`
	TextBytes  int    `json:"text_bytes"`
	EmptyPages []int  `json:"empty_pages,omitempty"`
}

func (e edition) receipt(id string) Receipt {
	r := Receipt{CaptureID: id, Source: e.Source, Origin: e.Origin, Engine: e.Engine, Version: e.Version, Language: e.Language, FirstPage: e.FirstPage, Bytes: e.Bytes, Pages: len(e.Pages)}
	for _, p := range e.Pages {
		r.TextBytes += len(p.Text)
		if strings.TrimSpace(p.Text) == "" {
			r.EmptyPages = append(r.EmptyPages, p.Number)
		}
	}
	return r
}
func (e edition) validate() error {
	if err := e.Source.validate(); err != nil {
		return err
	}
	if e.Schema != version || e.Bytes < 1 || e.Bytes > maxSource || e.FirstPage < 1 || e.FirstPage > 10000 || !slices.Contains([]string{"text", "alto", "pdftext", "tesseract", "vision"}, e.Engine) || !label(e.Version, 320) || e.Language != "" && !label(e.Language, 96) || len(e.Pages) < 1 || len(e.Pages) > 100 {
		return invalid("invalid newspaper capture")
	}
	if e.Origin != "local_import" && e.Origin != "oregon" {
		return invalid("unknown newspaper origin")
	}
	if e.Origin == "oregon" {
		if len(e.Pages) != 1 || e.Engine != "text" || !validOregon(e) {
			return invalid("invalid Oregon capture")
		}
	}
	n := 0
	text := false
	for i, p := range e.Pages {
		if p.Number < 1 || p.Number > 1000000 || i > 0 && p.Number != e.Pages[i-1].Number+1 {
			return invalid("invalid newspaper page sequence")
		}
		n += len(p.Text)
		if n > maxText || len(p.Text) > maxPage {
			return budget("maximum 512 KiB per page and 4 MiB per import")
		}
		if !utf8.ValidString(p.Text) || strings.ContainsRune(p.Text, 0) {
			return invalid("expected UTF-8 newspaper text")
		}
		if strings.TrimSpace(p.Text) != "" {
			text = true
		}
	}
	if !text {
		return fail("missing_text", "no readable text on selected pages")
	}
	return nil
}

func readRegular(path string, max int) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, invalid("expected a regular file")
	}
	if info.Size() > int64(max) {
		return nil, budget("file exceeds remaining newspaper budget")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fail("store_error", "cannot open newspaper file")
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(info, st) {
		return nil, invalid("newspaper file changed while opening")
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil || len(b) != int(info.Size()) {
		return nil, fail("store_error", "cannot read stable newspaper file")
	}
	return b, nil
}
func save(ctx context.Context, root string, e edition) (Receipt, error) {
	if err := e.validate(); err != nil {
		return Receipt{}, err
	}
	b, err := json.Marshal(e)
	if err != nil || len(b) > maxFile {
		return Receipt{}, budget("encoded newspaper exceeds 8 MiB")
	}
	id := snapshot.Hash(b)
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	dir := filepath.Join(root, folder)
	problem := fail("store_error", "cannot install private newspaper text")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Receipt{}, problem
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return Receipt{}, problem
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return Receipt{}, problem
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if cerr := f.Close(); err != nil || cerr != nil || os.Chmod(f.Name(), 0400) != nil {
		return Receipt{}, problem
	}
	path := filepath.Join(dir, id+".json")
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if err := os.Link(f.Name(), path); err != nil && !os.IsExist(err) {
		return Receipt{}, problem
	}
	if saved, err := readRegular(path, maxFile); err != nil || !bytes.Equal(saved, b) {
		return Receipt{}, fail("digest_mismatch", "conflicting newspaper edition")
	}
	return e.receipt(id), nil
}

func captures(dir, id string, limit int) ([]string, error) {
	missing := fail("capture_not_found", "newspaper capture not found")
	if id != "" && !snapshot.DigestPattern.MatchString(id) {
		return nil, invalid("invalid newspaper capture ID")
	}
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		if id != "" {
			return nil, missing
		}
		return nil, nil
	}
	if err != nil || !st.IsDir() {
		return nil, fail("store_error", "invalid newspaper directory")
	}
	if id != "" {
		if _, err := os.Lstat(filepath.Join(dir, id+".json")); os.IsNotExist(err) {
			return nil, missing
		}
		return []string{id}, nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil, fail("store_error", "cannot open newspaper directory")
	}
	defer d.Close()
	files, err := d.Readdirnames(limit + 1)
	if err != nil && err != io.EOF {
		return nil, fail("store_error", "cannot list newspaper directory")
	}
	if len(files) > limit {
		if limit == 256 {
			return nil, budget("run index_newspapers or pin a capture above 256 newspaper editions")
		}
		return nil, budget("too many captures for a newspaper index")
	}
	var ids []string
	for _, f := range files {
		if strings.HasPrefix(f, ".pending-") {
			continue
		}
		name, ok := strings.CutSuffix(f, ".json")
		if !ok || !snapshot.DigestPattern.MatchString(name) {
			return nil, fail("store_error", "unexpected newspaper entry")
		}
		ids = append(ids, name)
	}
	slices.Sort(ids)
	return ids, nil
}
func walkFiles(ctx context.Context, root string, ids []string, remaining int, visit func(Receipt, []Page) error) error {
	dir := filepath.Join(root, folder)
	for _, key := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := readRegular(filepath.Join(dir, key+".json"), min(maxFile, remaining))
		if err != nil {
			return err
		}
		remaining -= len(b)
		if snapshot.Hash(b) != key {
			return fail("digest_mismatch", "newspaper capture changed")
		}
		var e edition
		if !jsoncheck.UniqueJSON(b) || json.Unmarshal(b, &e) != nil || e.validate() != nil {
			return fail("invalid_capture", "invalid newspaper text envelope")
		}
		if err := visit(e.receipt(key), e.Pages); err != nil {
			return err
		}
	}
	return nil
}
