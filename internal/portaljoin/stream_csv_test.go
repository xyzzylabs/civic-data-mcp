package portaljoin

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

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

func TestCSVStreamParity(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "parts", "\ufeff id ;hidden;name\r\n01;zero;\"a; b\r\n\"\"quote\"\"\"\r\n02;two;à\r\n", "name", "id")
	b := installCSV(t, root, "parts", "name,id,irrelevant\nGr\xe0cia \x80,03,excluded", "name", "id")
	for _, in := range []Input{{TableID: a.ID}, {TableID: b.ID}, {TableIDs: []string{a.ID, b.ID}}} {
		material, err := loadInput(t.Context(), root, in.TableID, in.TableIDs, nil, new(int))
		if err != nil {
			t.Fatal(err)
		}
		var rows []Row
		got, err := scanCSV(t.Context(), root, in, func(keys, values []string) error {
			if len(keys) != 2 || (in.TableID != b.ID && !slices.Equal(keys, []string{"id", "name"})) {
				t.Fatalf("projection %v", keys)
			}
			out := Row{}
			for i, k := range keys {
				out[k] = values[i]
			}
			rows = append(rows, out)
			return nil
		})
		if err != nil || !reflect.DeepEqual(got, material.scope) || !reflect.DeepEqual(rows, material.rows) {
			t.Fatalf("%v\n%#v %#v\n%#v %#v", err, got, material.scope, rows, material.rows)
		}
	}
	for _, sep := range []string{"|", "\t", ",", ";"} {
		data := "x" + sep + "a\n1" + sep + "\"" + strings.Repeat(sep, 9000) + "\""
		id := installCSV(t, root, "quoted", data).ID
		_, err := scanCSV(t.Context(), root, Input{TableID: id}, func(keys, v []string) error {
			if v[1] != strings.Repeat(sep, 9000) {
				t.Fatal("quoted value was split")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestCSVStreamDamagedInput(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "parts", "key,x\n1,a\n2,b", "key")
	b := installCSV(t, root, "parts", "key,x\n3,c\n4,d", "key")
	f := filepath.Join(root, tableDir, b.ID, "source")
	if err := os.Chmod(f, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("key,x\n3,c\n4,e"), 0600); err != nil {
		t.Fatal(err)
	}
	in := Input{TableIDs: []string{a.ID, b.ID}}
	got, err := scanCSV(t.Context(), root, in, nil)
	if err == nil || err.(*snapshot.Error).Code != "digest_mismatch" || got.Rows != 0 {
		t.Fatal(err, got)
	}
	for _, bad := range []Input{{}, {TableIDs: []string{a.ID}}, {TableID: a.ID, FullCube: true}, {TableIDs: []string{a.ID, a.ID}}, {TableID: a.ID, SampleID: a.ID}, {TableID: a.ID, TableIDs: in.TableIDs}, {TableID: "../"}, {TableIDs: []string{a.ID, installCSV(t, root, "other", "key,x\n1,a", "key").ID}}} {
		if _, err := scanCSV(t.Context(), root, bad, nil); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := scanCSV(ctx, root, Input{TableID: a.ID}, func(_, _ []string) error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	stop := errors.New("visitor stopped")
	if _, err := scanCSV(t.Context(), root, Input{TableID: a.ID}, func(_, _ []string) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
}

func TestCSVStreamDetectsMidScanMutation(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "large", "id,x\n"+strings.Repeat("12,ok\n", 50000), "id")
	f := filepath.Join(root, tableDir, a.ID, "source")
	if err := os.Chmod(f, 0600); err != nil {
		t.Fatal(err)
	}
	first := true
	got, err := scanCSV(t.Context(), root, Input{TableID: a.ID}, func(_, _ []string) error {
		if first {
			first = false
			w, err := os.OpenFile(f, os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer w.Close()
			_, err = w.WriteAt([]byte("X"), int64(a.Bytes-2))
			return err
		}
		return nil
	})
	if err == nil || err.(*snapshot.Error).Code != "digest_mismatch" || got.Rows != 0 {
		t.Fatal(err, got)
	}
}

func TestCSVStreamInvalidImports(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "input")
	for _, body := range []string{"id,x\n", "\xa0<html>,x\n1,a", "id,x\n1,\x00", "id,x\n1,\x81", "id,x\n1,a\n2,\"broken", "id,x\n1,a\n2,b,extra", "id,id\n1,1", "id,x\n1," + strings.Repeat(",", 600), "id,x\n1,\"" + strings.Repeat("a\n", maxCSVRecord/2) + "\"", "id," + strings.Repeat("a", maxCSVHeader) + "\n1,a"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		pin := TablePin{DatasetID: "test", Format: "csv", URL: "https://example.org/a", AccessDate: "2024-01-01", SHA256: snapshot.Hash([]byte(body)), Columns: []string{"id"}}
		raw, _ := json.Marshal(pin)
		if _, err := ImportTable(root, path, bytes.NewReader(raw)); err == nil {
			t.Fatalf("accepted %.80q", body)
		}
		if entries, _ := os.ReadDir(filepath.Join(root, tableDir)); len(entries) != 0 {
			t.Fatal("partial install")
		}
	}
}

func TestCSVStreamBeyondMaterialization(t *testing.T) {
	root := t.TempDir()
	const rows = 500001
	body := "a,b\n" + strings.Repeat("01,2\n", rows)
	a := installCSV(t, root, "beyond", body)
	if a.Rows != rows {
		t.Fatal(a)
	}
	seen := 0
	got, err := scanCSV(t.Context(), root, Input{TableID: a.ID}, func(k, v []string) error {
		seen++
		if v[0] != "01" {
			t.Fatal(v)
		}
		return nil
	})
	if err != nil || seen != rows || got.Rows != rows {
		t.Fatal(got, err, seen)
	}
	src := filepath.Join(root, tableDir, a.ID, "source")
	for _, scan := range []csvScan{{bytes: maxCSVTotalBytes}, {rows: maxCSVTotalRows}, {cells: maxCSVTotalCells}} {
		if _, err := scan.part(t.Context(), src, a.Pin, a.ID, ""); err == nil || err.(*snapshot.Error).Code != "budget_exceeded" {
			t.Fatal(err)
		}
	}
}

func TestCSVStreamUTF8Boundary(t *testing.T) {
	for _, r := range []string{"é", "€", "𐍈"} {
		for i := 1; i < len(r); i++ {
			body := strings.Repeat("a", (128<<10)-i) + r + "\n"
			head, valid, nul, err := inspectCSV(t.Context(), strings.NewReader(body), int64(len(body)))
			if err != nil || !valid || nul || string(head) != body {
				t.Fatal(r, i, valid, err)
			}
		}
	}
}
