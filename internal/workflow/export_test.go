package workflow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func TestPagedExport(t *testing.T) {
	type input struct {
		Offset int `json:"offset,omitempty"`
	}
	tool := module.ToolOf("analyze_table", "test", func(_ context.Context, _ string, q input) (record, error) {
		if q.Offset == 1 {
			return record{"rows": []record{{"site": "02", "n": nil, "mean": 2.5, "measured": false}}}, nil
		}
		return record{"rows": []record{{"site": "01", "n": 0, "mean": 1, "measured": true}}, "next_offset": 1}, nil
	})
	run := func(format, pages string) (string, ExportReceipt) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "out")
		args := []string{"-tool", tool.Name, "-out", path, "-format", format, "-max-pages", pages}
		out, err := ExportResult(t.Context(), "", []module.Tool{tool}, args, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil || out.SHA256 != snapshot.Hash(raw) || len(out.PageSHA256) != out.Pages {
			t.Fatal("broken receipt", err)
		}
		if _, err := ExportResult(t.Context(), "", []module.Tool{tool}, args, strings.NewReader("{}")); err == nil {
			t.Fatal("overwrote output")
		}
		return path, out
	}
	path, one := run("csv", "1")
	raw, _ := os.ReadFile(path)
	if string(raw) != "mean,measured,n,site\n1,true,0,01\n" || !one.More || one.Next == nil || one.Pages != 1 {
		t.Fatal("wrong CSV or continuation", one, string(raw))
	}
	path, out := run("parquet", "2")
	if out.More || out.Next != nil || out.Rows != 2 || out.Pages != 2 {
		t.Fatal("paging", out)
	}
	type item struct {
		Mean     *float64 `parquet:"mean,optional"`
		Measured *bool    `parquet:"measured,optional"`
		N        *int64   `parquet:"n,optional"`
		Site     *string  `parquet:"site,optional"`
	}
	got, err := parquet.ReadFile[item](path)
	if err != nil || len(got) != 2 || *got[0].Site != "01" || *got[0].N != 0 || got[1].N != nil || *got[1].Mean != 2.5 || *got[1].Measured {
		t.Fatal("wrong Parquet types or nulls", err, got)
	}
}

func TestExportGuards(t *testing.T) {
	path := filepath.Join(t.TempDir(), "points")
	p := record{"rows": []record{{"lat": "41.39", "lon": 2.17}}}
	reader := module.ToolOf("read_table", "test", func(_ context.Context, _ string, q record) (record, error) { return p, nil })
	run := func(ctx context.Context, tool, request string, flags ...string) error {
		t.Helper()
		args := append([]string{"-tool", tool, "-out", path, "-format", "geojson", "-max-pages", "2"}, flags...)
		_, err := ExportResult(ctx, "", []module.Tool{reader}, args, strings.NewReader(request))
		return err
	}
	coords := []string{"-lat-field", "lat", "-lon-field", "lon"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if run(ctx, reader.Name, "{}", coords...) == nil || run(t.Context(), "other", "{}", coords...) == nil || run(t.Context(), reader.Name, "{}") == nil || run(t.Context(), reader.Name, `{"x":1,"x":2}`, coords...) == nil || run(t.Context(), reader.Name, `{"live_portals":["test"]}`, coords...) == nil {
		t.Fatal("missing export guard")
	}
	p["next_offset"] = 1
	if run(t.Context(), reader.Name, "{}", coords...) == nil {
		t.Fatal("accepted repeated continuation")
	}
	delete(p, "next_offset")
	p["rows"].([]record)[0]["lat"] = "91"
	if run(t.Context(), reader.Name, "{}", coords...) == nil {
		t.Fatal("accepted invalid latitude")
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 0 {
		t.Fatal("left incomplete file")
	}
	p["rows"].([]record)[0]["lat"] = "41.39"
	if err := run(t.Context(), reader.Name, "{}", coords...); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !json.Valid(raw) || !strings.Contains(string(raw), `"coordinates":[2.17,41.39]`) {
		t.Fatal("coordinate order", string(raw))
	}
}

func TestNativeProjections(t *testing.T) {
	q := record{"columns": []any{"id"}, "rows": []any{[]any{"01"}}, "groups": []any{}}
	rows, err := records("query_data", q)
	if err != nil || len(rows) != 1 || rows[0]["id"] != "01" {
		t.Fatal("empty groups hid data rows")
	}
	q["groups"] = []any{record{"key": "01"}}
	if got, e := records("query_data", q); e != nil || len(got) != 1 || got[0]["key"] != "01" {
		t.Fatal("group export")
	}
	if got, e := records("get_station_history", record{"request": record{"at": "2025-01-01T00:00:00Z"}, "position": nil}); e != nil || len(got) != 1 {
		t.Fatal("discarded unknown position")
	}
}
