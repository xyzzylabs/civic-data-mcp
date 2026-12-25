// Package tables reads digest-pinned local files independent of publisher adapters.
package tables

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const TableDir = "portal-tables"
const PinLimit = 16 << 10

// TablePin describes the operator's complete local file. URLs are citations
// only. The content digest must be supplied before importing any bytes.
type TablePin struct {
	DatasetID  string   `json:"dataset_id"`
	Format     string   `json:"format"`
	URL        string   `json:"url"`
	AccessDate string   `json:"access_date"`
	SHA256     string   `json:"sha256"`
	Columns    []string `json:"columns,omitempty"`
}

type TableInfo struct {
	ID    string   `json:"table_id"`
	Pin   TablePin `json:"pin"`
	Rows  int      `json:"rows"`
	Bytes int      `json:"bytes"`
	Note  string   `json:"note,omitempty"`
}

func decodePin(b []byte) (TablePin, error) {
	var p TablePin
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if len(b) > PinLimit || !jsoncheck.UniqueJSON(b) || d.Decode(&p) != nil || strings.TrimSpace(p.DatasetID) == "" || len(p.DatasetID) > 160 || !snapshot.DigestPattern.MatchString(p.SHA256) {
		return p, invalid("provide a table pin with dataset_id, format, url, access_date and sha256")
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(p.URL) > 2048 {
		return p, invalid("expected a public HTTPS source URL without credentials")
	}
	if _, err := time.Parse(time.DateOnly, p.AccessDate); err != nil {
		return p, invalid("access_date must be YYYY-MM-DD")
	}
	if !slices.Contains([]string{"csv", "json", "geojson", "parquet"}, p.Format) {
		return p, invalid("format must be csv, json, geojson or parquet")
	}
	if len(p.Columns) > 64 {
		return p, invalid("project up to 64 fields")
	}
	for i, k := range p.Columns {
		if strings.TrimSpace(k) == "" || len(k) > 256 || slices.Contains(p.Columns[:i], k) {
			return p, invalid("use distinct nonempty field names")
		}
	}
	return p, nil
}
func (p TablePin) Streamable() bool { return p.Format == "csv" || p.Format == "parquet" }
func (p TablePin) limit() int64 {
	if p.Format == "csv" {
		return 192 << 20
	}
	return 48 << 20
}

func fileBytes(name string, limit int64) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fail("missing_file", "expected a local regular file")
	}
	if info.Size() > limit {
		return nil, fail("budget_exceeded", "table file exceeds the format byte budget")
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, fail("store_error", "cannot open table file")
	}
	defer f.Close()
	b := make([]byte, info.Size())
	if _, err := io.ReadFull(f, b); err != nil {
		return nil, fail("store_error", "cannot read table file")
	}
	var extra [1]byte
	if _, err := f.Read(extra[:]); err != io.EOF {
		return nil, fail("store_error", "table changed while reading")
	}
	return b, nil
}

// ImportTable runs only in the operator CLI. MCP can reference a previously
// installed table by digest, never a path. Publish both files atomically.
func ImportTable(root, path string, in io.Reader) (TableInfo, error) {
	return ImportWithDecoder(root, path, in, nil)
}

// Decoder validates a non-streaming format registered by the embedding
// application. The input is bounded and the source digest has been verified.
type Decoder func(pin TablePin, id string, raw []byte) (TableInfo, error)

// ImportWithDecoder extends the file importer with a JSON/GeoJSON reader.
// The standalone binary does not need those dependencies.
func ImportWithDecoder(root, path string, in io.Reader, decode Decoder) (TableInfo, error) {
	b, err := io.ReadAll(io.LimitReader(in, PinLimit+1))
	if err != nil {
		return TableInfo{}, invalid("cannot read pin")
	}
	p, err := decodePin(b)
	if err != nil {
		return TableInfo{}, err
	}
	if !p.Streamable() && decode == nil {
		return TableInfo{}, invalid("this importer accepts CSV or flat Parquet")
	}
	canonical, _ := json.Marshal(p)
	if len(canonical) > PinLimit {
		return TableInfo{}, invalid("encoded pin exceeds 16 KiB")
	}
	id := snapshot.Hash(canonical)
	dir := filepath.Join(root, TableDir)
	diskErr := fail("store_error", "cannot install local table")
	if os.MkdirAll(dir, 0700) != nil || !isDir(dir) {
		return TableInfo{}, diskErr
	}
	dest := filepath.Join(dir, id)
	verify := func() (TableInfo, error) {
		stored, err := ReadPin(root, id)
		if err != nil {
			return TableInfo{}, err
		}
		return stageTable(filepath.Join(dest, "source"), stored, id, "", decode)
	}
	if _, err := os.Lstat(dest); err == nil {
		// Idempotent imports still verify both copies, but need no
		// temporary disk space or write access to the installed table.
		if _, err := stageTable(path, p, id, "", decode); err != nil {
			return TableInfo{}, err
		}
		return verify()
	}
	tmp, err := os.MkdirTemp(dir, ".pending-")
	if err != nil {
		return TableInfo{}, diskErr
	}
	defer os.RemoveAll(tmp)
	if os.WriteFile(filepath.Join(tmp, "pin.json"), canonical, 0400) != nil {
		return TableInfo{}, diskErr
	}
	target := filepath.Join(tmp, "source")
	info, err := stageTable(path, p, id, target, decode)
	if err != nil {
		return TableInfo{}, err
	}
	if os.Rename(tmp, dest) != nil {
		if isDir(dest) {
			return verify()
		}
		return TableInfo{}, diskErr
	}
	return info, nil
}

func stageTable(path string, p TablePin, id, target string, decode Decoder) (TableInfo, error) {
	ctx := context.Background()
	if p.Streamable() {
		var scan csvScan
		return scan.part(ctx, path, p, id, target)
	}
	data, err := fileBytes(path, p.limit())
	if err != nil {
		return TableInfo{}, err
	}
	if snapshot.Hash(data) != p.SHA256 {
		return TableInfo{}, fail("digest_mismatch", "local table differs from its pinned digest")
	}
	info, err := decode(p, id, data)
	if err != nil {
		return TableInfo{}, err
	}
	if target != "" && os.WriteFile(target, data, 0400) != nil {
		return TableInfo{}, fail("store_error", "cannot install local table")
	}
	return info, nil
}

func isDir(name string) bool { st, err := os.Lstat(name); return err == nil && st.IsDir() }

func ReadPin(root, id string) (TablePin, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return TablePin{}, invalid("expected a table_id SHA-256")
	}
	dir := filepath.Join(root, TableDir)
	base := filepath.Join(dir, id)
	if !isDir(dir) || !isDir(base) {
		return TablePin{}, fail("table_not_found", "local table unavailable")
	}
	raw, err := fileBytes(filepath.Join(base, "pin.json"), PinLimit)
	if err != nil || snapshot.Hash(raw) != id {
		return TablePin{}, fail("digest_mismatch", "local table pin changed")
	}
	return decodePin(raw)
}

// Materialize loads a small pinned table for callers that require the
// complete source bytes. The streaming reader has separate, higher limits.
func Materialize(root, id string) (TablePin, []byte, error) {
	p, err := ReadPin(root, id)
	if err != nil {
		return TablePin{}, nil, err
	}
	data, err := fileBytes(filepath.Join(root, TableDir, id, "source"), p.limit())
	if err != nil {
		return TablePin{}, nil, err
	}
	if snapshot.Hash(data) != p.SHA256 {
		return TablePin{}, nil, fail("digest_mismatch", "local table differs from its pinned digest")
	}
	return p, data, nil
}
