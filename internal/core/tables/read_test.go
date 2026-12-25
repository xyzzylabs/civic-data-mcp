package tables

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func install(t *testing.T, root string, data []byte, format string, columns ...string) TableInfo {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	pin := TablePin{DatasetID: "test", Format: format, URL: "https://example.org/data", AccessDate: "2024-01-02", SHA256: snapshot.Hash(data), Columns: columns}
	b, err := json.Marshal(pin)
	if err != nil {
		t.Fatal(err)
	}
	info, err := ImportTable(root, path, bytes.NewReader(b))
	if err != nil || info.ID != snapshot.Hash(b) || !reflect.DeepEqual(info.Pin, pin) {
		t.Fatal(info, err)
	}
	return info
}

func TestReadProjectionAndPaging(t *testing.T) {
	root := t.TempDir()
	info := install(t, root, []byte("key,name,hidden\n001,Gràcia,x\n002,,y\n003,\"two\nlines\",z\n"), "csv", "key", "name")
	req := ReadRequest{TableID: info.ID, Columns: []string{"name", "key"}, Limit: 2}
	got, err := Read(t.Context(), root, req)
	if err != nil || got.TotalRows != 3 || len(got.Rows) != 2 || !slices.Equal(got.Columns, req.Columns) || got.Rows[0]["key"] != "001" || got.Rows[0]["name"] != "Gràcia" || got.Rows[1]["name"] != "" || len(got.Rows[0]) != 2 || got.NextOffset == nil || *got.NextOffset != 2 {
		t.Fatal(got, err)
	}
	hash := got.ResultSHA256
	got.ResultSHA256 = ""
	b, err := json.Marshal(got)
	if err != nil || snapshot.Hash(b) != hash {
		t.Fatal(hash, err)
	}
	req.Offset = *got.NextOffset
	last, err := Read(t.Context(), root, req)
	if err != nil || len(last.Rows) != 1 || last.Rows[0]["name"] != "two\nlines" || last.NextOffset != nil || last.ResultSHA256 == hash {
		t.Fatal(last, err)
	}
	empty, err := Read(t.Context(), root, ReadRequest{TableID: info.ID, Offset: 3})
	if err != nil || empty.Rows == nil || len(empty.Rows) != 0 || empty.NextOffset != nil || empty.Limit != 10 || !slices.Equal(empty.Columns, []string{"key", "name"}) {
		t.Fatal(empty, err)
	}
	for _, bad := range []ReadRequest{
		{TableID: info.ID, Columns: []string{"hidden"}}, {TableID: info.ID, Columns: []string{"name", "name"}}, {TableID: info.ID, Columns: []string{""}},
		{TableID: info.ID, Columns: make([]string, 65)}, {TableID: info.ID, Offset: -1}, {TableID: info.ID, Offset: maxCSVFileRows + 1}, {TableID: info.ID, Limit: -1}, {TableID: info.ID, Limit: 21}, {TableID: "../source"}, {},
	} {
		r, err := Read(t.Context(), root, bad)
		if err == nil || r.Rows != nil || r.ResultSHA256 != "" {
			t.Fatal(bad, r, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(ctx, root, req); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestReadVerifyBeforeReturning(t *testing.T) {
	for _, file := range []string{"pin.json", "source"} {
		t.Run(file, func(t *testing.T) {
			root := t.TempDir()
			a := install(t, root, []byte("x,y\n1,a\n2,b\n3,c"), "csv")
			path := filepath.Join(root, TableDir, a.ID, file)
			if err := os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("x,y\n1,a\n2,b\n3,d"), 0600); err != nil {
				t.Fatal(err)
			}
			v, err := Read(t.Context(), root, ReadRequest{TableID: a.ID, Limit: 1})
			var e *snapshot.Error
			if !errors.As(err, &e) || e.Code != "digest_mismatch" || v.Rows != nil || v.ResultSHA256 != "" {
				t.Fatal(v, err)
			}
		})
	}
}

func TestReadPageBudget(t *testing.T) {
	root := t.TempDir()
	a := install(t, root, []byte("id,text\n001,"+strings.Repeat("x", outputLimit)), "csv")
	if page, err := Read(t.Context(), root, ReadRequest{TableID: a.ID}); err == nil || page.Rows != nil || page.ResultSHA256 != "" {
		t.Fatal(err)
	}
	if page, err := Read(t.Context(), root, ReadRequest{TableID: a.ID, Columns: []string{"id"}}); err != nil || page.Rows[0]["id"] != "001" {
		t.Fatal(page, err)
	}
}

func TestReadParquetNull(t *testing.T) {
	type record struct {
		Code  string  `parquet:"code"`
		Label *string `parquet:"label,optional"`
	}
	var buf bytes.Buffer
	empty := ""
	if err := parquet.Write(&buf, []record{{Code: "01"}, {Code: "02", Label: &empty}}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	a := install(t, root, buf.Bytes(), "parquet")
	page, err := Read(t.Context(), root, ReadRequest{TableID: a.ID})
	if err != nil || page.TotalRows != 2 || page.Rows[0]["code"] != "01" || page.Rows[1]["label"] != "" {
		t.Fatal(page, err)
	}
	if v, ok := page.Rows[0]["label"]; !ok || v != nil {
		t.Fatal(page)
	}
}

func TestImportUnsupportedFormat(t *testing.T) {
	pin := TablePin{DatasetID: "outside", Format: "json", URL: "https://example.org/table", AccessDate: "2024-01-01", SHA256: snapshot.Hash(nil)}
	b, err := json.Marshal(pin)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ImportTable(t.TempDir(), "", bytes.NewReader(b))
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != "invalid_request" {
		t.Fatal(err)
	}
}
