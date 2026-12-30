package sourcedir

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const folder = "source-directories"

type Receipt struct {
	Version    string `json:"version"`
	URL        string `json:"url"`
	AccessDate string `json:"access_date"`
	SHA        string `json:"sha256"`
	Bytes      int    `json:"bytes"`
	Family     string `json:"api"`
	Entries    int    `json:"entries"`
	Total      *int   `json:"publisher_total,omitempty"`
}
type ImportResult struct {
	ID     string  `json:"directory_id"`
	Source Receipt `json:"source"`
	Note   string  `json:"note"`
}

func limited(r io.Reader, n int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(n)+1))
	if err != nil || len(b) > n {
		return nil, fail("read_failed", "unreadable document or byte limit exceeded")
	}
	return b, nil
}
func read(path string, n int) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > int64(n) {
		return nil, fail("invalid_directory", "expected a bounded local regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fail("read_failed", "cannot open local file")
	}
	defer f.Close()
	return limited(f, n)
}
func isDir(path string) bool { info, err := os.Lstat(path); return err == nil && info.IsDir() }

// Install is restricted to the operator command. Online mode reads one
// explicit HTTPS metadata document, with redirects and link traversal off.
func Install(ctx context.Context, store, path, source, date, pin string, online bool) (ImportResult, error) {
	var zero ImportResult
	var raw []byte
	var err error
	if store == "" || source == "" || reference(source) == "" || (pin != "" && !snapshot.DigestPattern.MatchString(pin)) {
		return zero, invalid("provide a private store, public HTTPS URL and optional SHA-256")
	}
	if online {
		if date != "" || path != "" {
			return zero, invalid("online mode does not take a file or access date")
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
		if e != nil {
			return zero, invalid("invalid metadata URL")
		}
		if isDatosIndex(req.URL.Host, req.URL.Path) {
			req.Header.Set("Accept", "application/sparql-results+json")
		} else {
			req.Header.Set("Accept", "application/json, application/ld+json, application/geo+json")
		}
		client := publichttp.NewClient()
		defer client.CloseIdleConnections()
		res, e := client.Do(req)
		if e != nil {
			return zero, fail("fetch_failed", "metadata request failed")
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return zero, fail("fetch_failed", fmt.Sprintf("metadata request returned HTTP %d; expected HTTP 200", res.StatusCode))
		}
		if res.ContentLength > maxDocument {
			return zero, fail("fetch_failed", "metadata document exceeds 16 MiB")
		}
		raw, err = limited(res.Body, maxDocument)
		date = time.Now().UTC().Format(time.DateOnly)
	} else {
		if _, e := time.Parse(time.DateOnly, date); e != nil || pin == "" || path == "" {
			return zero, invalid("offline import requires a file, SHA-256 and access date")
		}
		raw, err = read(path, maxDocument)
	}
	if err != nil {
		return zero, err
	}
	digest := snapshot.Hash(raw)
	if pin != "" && digest != pin {
		return zero, fail("digest_mismatch", "directory bytes differ from pin")
	}
	d, err := parse(source, raw)
	if err != nil {
		return zero, err
	}
	rec := Receipt{formatVersion, source, date, digest, len(raw), d.family, len(d.rows), d.total}
	header, err := json.Marshal(rec)
	if err != nil {
		return zero, err
	}
	id := snapshot.Hash(header)
	result := ImportResult{id, rec, "One metadata document. No data downloads, link traversal, authorization or endpoint verification."}
	base := filepath.Join(store, folder)
	dest := filepath.Join(base, id)
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	if os.MkdirAll(base, 0700) != nil || !isDir(base) {
		return zero, fail("invalid_store", "cannot create directory store")
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		if _, _, err := openDirectory(store, id); err != nil {
			return zero, err
		}
		return result, nil
	}
	tmp, err := os.MkdirTemp(base, ".import-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(tmp)
	if err = os.WriteFile(filepath.Join(tmp, "source.json"), raw, 0600); err != nil {
		return zero, err
	}
	if err = os.WriteFile(filepath.Join(tmp, "receipt.json"), header, 0600); err != nil {
		return zero, err
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	if err = os.Rename(tmp, dest); err != nil {
		return zero, fail("write_failed", "cannot publish a new directory")
	}
	return result, nil
}

func receipt(store, id string) (Receipt, error) {
	var rec Receipt
	base := filepath.Join(store, folder)
	if !snapshot.DigestPattern.MatchString(id) || !isDir(base) || !isDir(filepath.Join(base, id)) {
		return rec, fail("directory_not_found", "unknown directory_id")
	}
	raw, err := read(filepath.Join(base, id, "receipt.json"), 16<<10)
	if err != nil || snapshot.Hash(raw) != id || json.Unmarshal(raw, &rec) != nil || hash(rec) != id || rec.Version != formatVersion || rec.URL == "" || reference(rec.URL) == "" || !snapshot.DigestPattern.MatchString(rec.SHA) {
		return rec, mismatch()
	}
	return rec, nil
}
func mismatch() error { return fail("digest_mismatch", "changed directory metadata or document bytes") }
func openDirectory(store, id string) (directory, Receipt, error) {
	return readDirectory(store, id, false)
}

func readDirectory(store, id string, withDocs bool) (directory, Receipt, error) {
	var d directory
	rec, err := receipt(store, id)
	if err != nil {
		return d, rec, err
	}
	b, err := read(filepath.Join(store, folder, id, "source.json"), maxDocument)
	if err != nil || len(b) != rec.Bytes || snapshot.Hash(b) != rec.SHA {
		return d, rec, mismatch()
	}
	d, err = parseDirectory(rec.URL, b, withDocs)
	if err != nil || len(d.rows) != rec.Entries || d.family != rec.Family || hash(rec.Total) != hash(d.total) {
		return d, rec, mismatch()
	}
	return d, rec, nil
}
func names(store, subdir, suffix string) ([]string, error) {
	dir := filepath.Join(store, subdir)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil, nil
	}
	if !isDir(dir) {
		return nil, fail("invalid_store", "expected a directory")
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, fail("invalid_store", "unreadable directory store")
	}
	defer f.Close()
	entries, err := f.ReadDir(4097)
	if err != nil && err != io.EOF || len(entries) > 4096 {
		return nil, fail("budget_exceeded", "unreadable directory or more than 4096 entries")
	}
	var ids []string
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), suffix)
		if ok && snapshot.DigestPattern.MatchString(id) {
			if e.Type()&os.ModeSymlink != 0 || (suffix == "" && !e.IsDir() || suffix != "" && !e.Type().IsRegular()) {
				return nil, fail("invalid_store", "invalid directory entry")
			}
			ids = append(ids, id)
		}
	}
	return ids, nil
}
