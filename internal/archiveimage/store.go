package archiveimage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	folder      = "archive-images"
	version     = "archive-images/v1"
	maxMetadata = 3 << 20
)

type entry struct {
	Schema   string   `json:"schema"`
	Search   *Search  `json:"search,omitempty"`
	Data     []byte   `json:"data,omitempty"`
	File     *Capture `json:"file,omitempty"`
	Imported bool     `json:"imported,omitempty"`
	Access   string   `json:"access_date"`
}

func today() string { return time.Now().UTC().Format(time.DateOnly) }
func day(s string) bool {
	d, e := time.Parse(time.DateOnly, s)
	return e == nil && d.Year() > 0 && s <= today()
}

func readRegular(path string, max int64) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, fail("capture_not_found", "expected a regular file")
	}
	if st.Size() <= 0 || st.Size() > max {
		return nil, fail("budget_exceeded", "empty or oversized image input")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fail("store_error", "cannot open archive file")
	}
	defer f.Close()
	if inside, e := f.Stat(); e != nil || !os.SameFile(st, inside) {
		return nil, fail("store_error", "archive file changed")
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) != st.Size() {
		return nil, fail("store_error", "incomplete archive file")
	}
	return b, nil
}
func loadFile(root, sub, name string, max int64, digest string) ([]byte, error) {
	dir := filepath.Join(root, sub)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return nil, fail("capture_not_found", "missing archive directory")
	}
	b, err := readRegular(filepath.Join(dir, name), max)
	if err != nil {
		return nil, err
	}
	if snapshot.Hash(b) != digest {
		return nil, fail("digest_mismatch", "archive metadata or image changed")
	}
	return b, nil
}

func write(root, suffix string, b []byte) (string, error) {
	dir := filepath.Join(root, folder)
	problem := fail("store_error", "cannot install private image capture")
	if os.MkdirAll(dir, 0700) != nil {
		return "", problem
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return "", problem
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return "", problem
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if e := f.Close(); err != nil || e != nil || os.Chmod(f.Name(), 0400) != nil {
		return "", problem
	}
	id := snapshot.Hash(b)
	if err = os.Link(f.Name(), filepath.Join(dir, id+suffix)); err != nil {
		if !os.IsExist(err) {
			return "", problem
		}
		if _, err = loadFile(root, folder, id+suffix, int64(len(b)), id); err != nil {
			return "", err
		}
	}
	return id, nil
}

func save(ctx context.Context, root string, x entry) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	b, err := json.Marshal(x)
	if err != nil || len(b) > maxMetadata {
		return Page{}, fail("budget_exceeded", "metadata too large")
	}
	id, err := write(root, ".json", b)
	if err != nil {
		return Page{}, err
	}
	return read(ctx, root, id)
}

func read(ctx context.Context, root, id string) (Page, error) { return replay(ctx, root, id, false) }

func replay(ctx context.Context, root, id string, onlyMetadata bool) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	if !snapshot.DigestPattern.MatchString(id) {
		return Page{}, invalid("expected a SHA-256 capture ID")
	}
	_, err := os.Lstat(filepath.Join(root, folder, id+".json"))
	if os.IsNotExist(err) {
		return manifest(ctx, root, id)
	}
	b, err := loadFile(root, folder, id+".json", maxMetadata, id)
	if err != nil {
		return Page{}, err
	}
	x, err := decodeEntry(b)
	if err != nil {
		return Page{}, err
	}
	if x.Search != nil {
		return parsePage(*x.Search, x.Data, id, x.Access)
	}
	if onlyMetadata {
		return Page{}, bad()
	}
	q := *x.File
	p, err := resolve(ctx, root, q)
	if err != nil {
		return Page{}, err
	}
	imageData, err := loadFile(root, folder, q.SHA+".jpg", imageLimit, q.SHA)
	if err != nil {
		return Page{}, err
	}
	r, err := inspect(q, p, imageData, x.Access, x.Imported)
	if err != nil {
		return Page{}, err
	}
	p.ID = id
	p.Image = &r
	return p, nil
}

func decodeEntry(b []byte) (entry, error) {
	var x entry
	if !jsoncheck.UniqueJSON(b) || json.Unmarshal(b, &x) != nil || x.Schema != version || !day(x.Access) {
		return entry{}, bad()
	}
	canonical, _ := json.Marshal(x)
	if !bytes.Equal(b, canonical) {
		return entry{}, bad()
	}
	if x.Search != nil {
		if x.File != nil || x.Imported {
			return entry{}, bad()
		}
	} else if x.File == nil || x.Data != nil || x.File.DryRun || !snapshot.DigestPattern.MatchString(x.File.SHA) || x.File.Metadata == "" || x.File.validate() != nil {
		return entry{}, bad()
	}
	return x, nil
}
