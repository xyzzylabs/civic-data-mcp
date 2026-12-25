package portaljoin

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

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const tableDir = "portal-tables"
const pinLimit = 16 << 10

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
	if len(b) > pinLimit || !tabular.UniqueJSON(b) || d.Decode(&p) != nil || strings.TrimSpace(p.DatasetID) == "" || len(p.DatasetID) > 160 || !snapshot.DigestPattern.MatchString(p.SHA256) {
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
func (p TablePin) streamable() bool { return p.Format == "csv" || p.Format == "parquet" }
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

func decodeTable(ctx context.Context, p TablePin, id string, b []byte) (table, error) {
	if ctx.Err() != nil {
		return table{}, ctx.Err()
	}
	if snapshot.Hash(b) != p.SHA256 {
		return table{}, fail("digest_mismatch", "local table differs from its pinned digest")
	}
	result, err := portals.LocalTable(b, p.Format, p.Columns)
	if err != nil {
		return table{}, err
	}
	if result.Mode != p.Format {
		return table{}, invalid("file content does not match the pinned format")
	}
	if len(result.Rows) == 0 {
		return table{}, invalid("table has no records")
	}
	if ctx.Err() != nil {
		return table{}, ctx.Err()
	}
	info := TableInfo{ID: id, Pin: p, Rows: len(result.Rows), Bytes: len(b), Note: result.Note}
	scope := fileScope(info)
	result.Request = scope.Query
	return table{scope: scope, fields: outputFields(result), rows: result.Rows}, nil
}

func fileScope(info TableInfo) Scope {
	p := info.Pin
	query := portals.Request{Portal: "file", DatasetID: p.DatasetID, Columns: p.Columns}
	return Scope{Portal: "file", DatasetID: p.DatasetID, Title: p.DatasetID, Mode: p.Format, Query: query, Pages: []PageInfo{}, Rows: info.Rows, Complete: true, Table: &info}
}

// ImportTable runs only in the operator CLI. MCP can reference a previously
// installed table by digest, never a path. Publish both files atomically.
func ImportTable(root, path string, in io.Reader) (TableInfo, error) {
	b, err := io.ReadAll(io.LimitReader(in, pinLimit+1))
	if err != nil {
		return TableInfo{}, invalid("cannot read pin")
	}
	p, err := decodePin(b)
	if err != nil {
		return TableInfo{}, err
	}
	canonical, _ := json.Marshal(p)
	if len(canonical) > pinLimit {
		return TableInfo{}, invalid("encoded pin exceeds 16 KiB")
	}
	id := snapshot.Hash(canonical)
	dir := filepath.Join(root, tableDir)
	diskErr := fail("store_error", "cannot install local table")
	if os.MkdirAll(dir, 0700) != nil || !isDir(dir) {
		return TableInfo{}, diskErr
	}
	dest := filepath.Join(dir, id)
	verify := func() (TableInfo, error) {
		if p.streamable() {
			s, err := scanCSV(context.Background(), root, Input{TableID: id}, nil)
			if err != nil {
				return TableInfo{}, err
			}
			return *s.Table, nil
		}
		existing, err := readTable(context.Background(), root, id)
		if err != nil {
			return TableInfo{}, err
		}
		return *existing.scope.Table, nil
	}
	if _, err := os.Lstat(dest); err == nil {
		// Idempotent imports still verify both copies, but need no
		// temporary disk space or write access to the installed table.
		if _, err := stageTable(path, p, id, ""); err != nil {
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
	info, err := stageTable(path, p, id, target)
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

func stageTable(path string, p TablePin, id, target string) (TableInfo, error) {
	ctx := context.Background()
	if p.streamable() {
		var scan csvScan
		return scan.part(ctx, path, p, id, target)
	}
	data, err := fileBytes(path, p.limit())
	if err != nil {
		return TableInfo{}, err
	}
	t, err := decodeTable(ctx, p, id, data)
	if err != nil {
		return TableInfo{}, err
	}
	if target != "" && os.WriteFile(target, data, 0400) != nil {
		return TableInfo{}, fail("store_error", "cannot install local table")
	}
	return *t.scope.Table, nil
}

func isDir(name string) bool { st, err := os.Lstat(name); return err == nil && st.IsDir() }

func readTablePin(root, id string) (TablePin, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return TablePin{}, invalid("expected a table_id SHA-256")
	}
	dir := filepath.Join(root, tableDir)
	base := filepath.Join(dir, id)
	if !isDir(dir) || !isDir(base) {
		return TablePin{}, fail("table_not_found", "local table unavailable")
	}
	raw, err := fileBytes(filepath.Join(base, "pin.json"), pinLimit)
	if err != nil || snapshot.Hash(raw) != id {
		return TablePin{}, fail("digest_mismatch", "local table pin changed")
	}
	return decodePin(raw)
}

func readTable(ctx context.Context, root, id string) (table, error) {
	p, err := readTablePin(root, id)
	if err != nil {
		return table{}, err
	}
	if p.Format == "parquet" {
		return readParquet(ctx, root, Input{TableID: id})
	}
	base := filepath.Join(root, tableDir, id)
	data, err := fileBytes(filepath.Join(base, "source"), p.limit())
	if err != nil {
		return table{}, err
	}
	return decodeTable(ctx, p, id, data)
}

// Files are concatenated in caller order. Identical bytes are rejected,
// but only the publisher or operator can establish disjoint source rows.
func loadInput(ctx context.Context, root, id string, parts, ids []string, budget *int) (table, error) {
	if id == "" && len(parts) == 0 {
		return load(ctx, root, ids, budget)
	}
	if len(ids) > 0 || id != "" && len(parts) > 0 {
		return table{}, invalid("choose only one of table_id, table_ids or capture_ids")
	}
	if id != "" {
		return readTable(ctx, root, id)
	}
	if len(parts) < 2 || len(parts) > 16 {
		return table{}, invalid("table_ids requires 2 to 16 partitions")
	}
	p, err := readTablePin(root, parts[0])
	if err != nil {
		return table{}, err
	}
	if p.Format == "parquet" {
		return readParquet(ctx, root, Input{TableIDs: parts})
	}
	var merged table
	var first TablePin
	seen := map[string]bool{}
	size := 0
	for i, key := range parts {
		if slices.Contains(parts[:i], key) {
			return table{}, invalid("repeated table partition")
		}
		part, err := readTable(ctx, root, key)
		if err != nil {
			return table{}, err
		}
		info := *part.scope.Table
		p := info.Pin
		if i == 0 {
			first = p
			merged.scope = part.scope
			merged.scope.Table = nil
			merged.fields = part.fields
		} else if seen[p.SHA256] || p.DatasetID != first.DatasetID || p.AccessDate != first.AccessDate || p.Format != first.Format || !slices.Equal(p.Columns, first.Columns) || !slices.Equal(merged.fields, part.fields) {
			return table{}, fail("incompatible_tables", "use distinct file partitions of one dataset, date, format and schema")
		}
		seen[p.SHA256] = true
		size += info.Bytes
		n := len(merged.rows) + len(part.rows)
		if n > 500000 || n*len(merged.fields) > 4000000 || size > 192<<20 {
			return table{}, fail("budget_exceeded", "partitioned input exceeds row, cell or byte budget")
		}
		merged.scope.Tables = append(merged.scope.Tables, info)
		merged.rows = append(merged.rows, part.rows...)
	}
	merged.scope.Rows = len(merged.rows)
	return merged, nil
}
func (in Input) files() []string {
	if in.SnapshotID != "" {
		return []string{in.SnapshotID}
	}
	if in.TableID != "" {
		return []string{in.TableID}
	}
	return in.TableIDs
}
