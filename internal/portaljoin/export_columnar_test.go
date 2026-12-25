package portaljoin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestExportParquetProjectedText(t *testing.T) {
	root := t.TempDir()
	csv := installCSV(t, root, "source", "z_code;hidden;amount\n001;omit;\n002;omit;0\n003;omit;\"a\nb\"", "z_code", "amount")
	out := filepath.Join(t.TempDir(), "derived.parquet")
	r, err := ExportParquet(t.Context(), root, csv.ID, out)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil || r.Rows != 3 || !reflect.DeepEqual(r.Source, csv) || r.Bytes != int64(len(data)) || r.SHA256 != snapshot.Hash(data) || r.SHA256 != r.Pin.SHA256 || r.Pin.Format != "parquet" || r.ValuesSHA256 == "" {
		t.Fatal(r, err)
	}
	file, err := parquet.OpenFile(bytes.NewReader(data), int64(len(data)))
	if err != nil || !reflect.DeepEqual(file.Schema().Columns(), [][]string{{"amount"}, {"z_code"}}) {
		t.Fatal("unexpected physical schema", err)
	}
	pin, _ := json.Marshal(r.Pin)
	derived, err := ImportTable(root, out, bytes.NewReader(pin))
	if err != nil {
		t.Fatal(err)
	}
	got, err := readTable(t.Context(), root, derived.ID)
	expected := []Row{{"z_code": "001", "amount": ""}, {"z_code": "002", "amount": "0"}, {"z_code": "003", "amount": "a\nb"}}
	if err != nil || !reflect.DeepEqual(got.rows, expected) {
		t.Fatal(got, err)
	}
	if _, err := ExportParquet(t.Context(), root, derived.ID, out+".second"); err == nil {
		t.Fatal("non-CSV export accepted")
	}
	if err := os.WriteFile(out, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportParquet(t.Context(), root, csv.ID, out); err == nil {
		t.Fatal("overwrite accepted")
	}
	if data, err := os.ReadFile(out); err != nil || string(data) != "keep me" {
		t.Fatal("overwritten output", err)
	}
}

func TestExportParquetRejectsTamperAndEmpty(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	csv := installCSV(t, root, "source", "id,n\n1,0")
	path := filepath.Join(root, tableDir, csv.ID, "source")
	out := filepath.Join(dir, "derived.parquet")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ExportParquet(ctx, root, csv.ID, out); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("id,n\n1,1"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ExportParquet(t.Context(), root, csv.ID, out); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	// A header-only source cannot be installed by ImportTable. Exercise a
	// manually assembled store to ensure the writer never dereferences nil.
	for _, raw := range []string{"", "id,n\n"} {
		pin := csv.Pin
		pin.SHA256 = snapshot.Hash([]byte(raw))
		b, _ := json.Marshal(pin)
		id := snapshot.Hash(b)
		base := filepath.Join(root, tableDir, id)
		if err := os.Mkdir(base, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "pin.json"), b, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "source"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ExportParquet(t.Context(), root, id, out); err == nil {
			t.Fatal("empty table exported")
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("output or staging file leaked", entries, err)
	}
}

func TestExportParquetLargeText(t *testing.T) {
	root := t.TempDir()
	csv := installCSV(t, root, "long", "id,content\n001,"+strings.Repeat("x", 1<<20), "content")
	r, err := ExportParquet(t.Context(), root, csv.ID, filepath.Join(t.TempDir(), "long.parquet"))
	if err != nil || r.Rows != 1 {
		t.Fatal(r, err)
	}
}

func TestExportParquetRejectsOversizeDerivedPin(t *testing.T) {
	root := t.TempDir()
	names := make([]string, 64)
	for i := range names {
		names[i] = strings.Repeat("x", 249) + string(rune(0x100+i))
	}
	const ds = "wide"
	pin := TablePin{DatasetID: ds, Format: "csv", URL: "https://example.org/" + ds, AccessDate: "2025-01-02", SHA256: snapshot.Hash(nil), Columns: names}
	b, _ := json.Marshal(pin)
	names[0] = strings.Repeat("z", len(names[0])+pinLimit-len(b))
	csv := installCSV(t, root, ds, strings.Join(names, ",")+"\n"+strings.Repeat("1,", 63)+"1", names...)
	out := filepath.Join(t.TempDir(), "wide.parquet")
	if _, err := ExportParquet(t.Context(), root, csv.ID, out); err == nil {
		t.Fatal("unusable receipt accepted")
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatal("output exists", err)
	}
}
