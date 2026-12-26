package orthophoto

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const folder = "orthophotos"
const schema = "icgc-orthophoto/v1"

var (
	badStore = fail("store_error", "cannot access private orthophoto store")
	changed  = fail("digest_mismatch", "orthophoto bytes or receipt differ from their pin")
)

func regular(path string, limit int64) ([]byte, error) {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, os.ErrNotExist
	}
	if err != nil || !st.Mode().IsRegular() {
		return nil, badStore
	}
	if st.Size() > limit {
		return nil, fail("budget_exceeded", "orthophoto file exceeds size limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, badStore
	}
	defer f.Close()
	if s, err := f.Stat(); err != nil || !os.SameFile(st, s) {
		return nil, badStore
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) != st.Size() {
		return nil, badStore
	}
	return b, nil
}
func readLocal(root, name string, limit int64) ([]byte, error) {
	dir := filepath.Join(root, folder)
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, os.ErrNotExist
	}
	if err != nil || !st.IsDir() {
		return nil, badStore
	}
	return regular(filepath.Join(dir, name), limit)
}

// Immutable evidence files never replace earlier captures. Only a
// request-to-capture pointer may change on refresh or explicit import.
func save(root, name string, b []byte, replace bool) error {
	dir := filepath.Join(root, folder)
	if os.MkdirAll(dir, 0700) != nil {
		return badStore
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return badStore
	}
	target := filepath.Join(dir, name)
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return badStore
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if closeErr := f.Close(); err != nil || closeErr != nil || os.Chmod(f.Name(), 0400) != nil {
		return badStore
	}
	if replace {
		if st, err := os.Lstat(target); err == nil && !st.Mode().IsRegular() || err != nil && !os.IsNotExist(err) {
			return badStore
		}
		if os.Rename(f.Name(), target) != nil {
			return badStore
		}
	} else if err = os.Link(f.Name(), target); err != nil && !os.IsExist(err) {
		return badStore
	}
	verified, err := readLocal(root, name, int64(len(b)))
	if err != nil || !bytes.Equal(verified, b) {
		return changed
	}
	return nil
}

// Store metadata and probe cache entries under day-specific request keys.
// A bad entry or changed digest must never silently trigger another request.
func (e engine) cached(ctx context.Context, root, day, u string, limit int64, check func([]byte) error) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name := snapshot.Hash([]byte(day+"\n"+u)) + ".cache"
	// Bind the stored response to this request. A valid PNG moved
	// under another layer or date must fail before pixel inspection.
	seal := func(digest string) string { return snapshot.Hash([]byte(name + "\n" + digest)) }
	b, err := readLocal(root, name, limit+64)
	missing := errors.Is(err, os.ErrNotExist)
	if missing {
		b, err = e.read(ctx, u, limit)
		if err != nil {
			return "", err
		}
		if int64(len(b)) > limit {
			return "", fail("budget_exceeded", "ICGC response too large")
		}
	} else if err != nil {
		return "", err
	} else if len(b) <= 64 || seal(snapshot.Hash(b[64:])) != string(b[:64]) {
		return "", changed
	} else {
		b = b[64:]
	}
	if err := check(b); err != nil {
		return "", err
	}
	digest := snapshot.Hash(b)
	if missing {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := save(root, name, append([]byte(seal(digest)), b...), false); err != nil {
			return "", err
		}
	}
	return digest, nil
}

type manifest struct {
	Schema     string `json:"schema"`
	Frame      Frame  `json:"frame"`
	Origin     string `json:"origin"`
	AccessDate string `json:"access_date"`
	SHA256     string `json:"sha256"`
}
type Receipt struct {
	Period
	Area
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	URL         string    `json:"url"`
	RecordURL   string    `json:"record_url"`
	Attribution string    `json:"attribution"`
	License     string    `json:"license"`
	Terms       string    `json:"terms"`
	Origin      string    `json:"origin,omitempty"`
	AccessDate  string    `json:"access_date,omitempty"`
	Bytes       int       `json:"bytes,omitempty"`
	SHA256      string    `json:"sha256,omitempty"`
	ID          string    `json:"capture_id,omitempty"`
	Path        string    `json:"path,omitempty"`
	Coverage    *Coverage `json:"coverage,omitempty"`
	DryRun      bool      `json:"dry_run,omitempty"`
}

func preview(f Frame, p Period) Receipt {
	return Receipt{Period: p, Area: f.Area, Width: f.Width, Height: f.Height, URL: f.url(), RecordURL: description, Attribution: credit, License: license, Terms: terms}
}
func validDay(s string) bool {
	d, err := time.Parse(time.DateOnly, s)
	return err == nil && d.Year() > 0
}
func verify(ctx context.Context, m manifest, raw, b []byte) (Receipt, sample, error) {
	var empty sample
	if m.Schema != schema || !validDay(m.AccessDate) || (m.Origin != "local_import" && m.Origin != "icgc_wms") || m.Frame.Layer == "" || m.Frame.CRS == "" {
		return Receipt{}, empty, changed
	}
	if snapshot.Hash(b) != m.SHA256 {
		return Receipt{}, empty, changed
	}
	p, err := m.Frame.validate()
	if err != nil {
		return Receipt{}, empty, err
	}
	c, s, err := inspectJPEG(ctx, b, m.Frame)
	if err != nil {
		return Receipt{}, empty, err
	}
	if c.Status == "empty" || c.Status == "uniform" {
		return Receipt{}, empty, fail("no_coverage", "the requested frame was blank or uniform at this resolution")
	}
	r := preview(m.Frame, p)
	r.AccessDate, r.Origin, r.SHA256, r.Bytes, r.ID = m.AccessDate, m.Origin, m.SHA256, len(b), snapshot.Hash(raw)
	r.Coverage = &c
	r.Path = folder + "/" + m.SHA256 + ".jpg"
	return r, s, nil
}
func load(ctx context.Context, root, id string) (Receipt, sample, error) {
	var empty sample
	if !snapshot.DigestPattern.MatchString(id) {
		return Receipt{}, empty, invalid("expected orthophoto capture digest")
	}
	raw, err := readLocal(root, id+".json", 8192)
	if errors.Is(err, os.ErrNotExist) {
		return Receipt{}, empty, fail("capture_not_found", "orthophoto capture is missing")
	}
	if err != nil {
		return Receipt{}, empty, err
	}
	var m manifest
	if snapshot.Hash(raw) != id || json.Unmarshal(raw, &m) != nil || !snapshot.DigestPattern.MatchString(m.SHA256) {
		return Receipt{}, empty, changed
	}
	if canonical, err := json.Marshal(m); err != nil || !bytes.Equal(canonical, raw) {
		return Receipt{}, empty, changed
	}
	b, err := readLocal(root, m.SHA256+".jpg", maxJPEG)
	if err != nil {
		return Receipt{}, empty, changed
	}
	return verify(ctx, m, raw, b)
}
func install(ctx context.Context, root string, m manifest, b []byte) (Receipt, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return Receipt{}, badStore
	}
	r, _, err := verify(ctx, m, raw, b)
	if err != nil {
		return Receipt{}, err
	}
	if err = ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if err = save(root, r.SHA256+".jpg", b, false); err != nil {
		return Receipt{}, err
	}
	if err = save(root, r.ID+".json", raw, false); err != nil {
		return Receipt{}, err
	}
	if err = save(root, snapshot.Hash([]byte(r.URL))+".ref", []byte(r.ID), true); err != nil {
		return Receipt{}, err
	}
	return r, nil
}

type ImportRequest struct {
	Frame
	SourceURL  string `json:"source_url"`
	SHA256     string `json:"sha256"`
	AccessDate string `json:"access_date"`
}

// Import accepts a regular image and an operator-supplied digest and
// source URL. The URL must exactly match the canonical, derived WMS request.
// Filesystem access is available only in the full CLI.
func Import(ctx context.Context, root, path string, in io.Reader) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	pin, err := io.ReadAll(io.LimitReader(in, 8193))
	var q ImportRequest
	d := json.NewDecoder(bytes.NewReader(pin))
	d.DisallowUnknownFields()
	if err != nil || len(pin) > 8192 || !jsoncheck.UniqueJSON(pin) || d.Decode(&q) != nil {
		return Receipt{}, invalid("expected one orthophoto import manifest")
	}
	if _, err := q.Frame.validate(); err != nil {
		return Receipt{}, err
	}
	if q.SourceURL != q.url() || !validDay(q.AccessDate) || !snapshot.DigestPattern.MatchString(q.SHA256) {
		return Receipt{}, invalid("expected canonical WMS source_url, access_date and sha256")
	}
	b, err := regular(path, maxJPEG)
	if errors.Is(err, os.ErrNotExist) {
		return Receipt{}, invalid("missing orthophoto file")
	}
	if err != nil {
		return Receipt{}, err
	}
	return install(ctx, root, manifest{schema, q.Frame, "local_import", q.AccessDate, q.SHA256}, b)
}
