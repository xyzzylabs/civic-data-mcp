package tables

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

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
		if entries, _ := os.ReadDir(filepath.Join(root, TableDir)); len(entries) != 0 {
			t.Fatal("partial install")
		}
	}
}

func TestCSVScanLimits(t *testing.T) {
	root := t.TempDir()
	a := install(t, root, []byte("a,b\n01,2\n"), "csv")
	src := filepath.Join(root, TableDir, a.ID, "source")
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
