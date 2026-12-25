package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

func install(t *testing.T, root string, data []byte, format string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rows")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	pin := tables.TablePin{DatasetID: "test", Format: format, AccessDate: "2024-01-01", URL: "https://example.org/data", SHA256: snapshot.Hash(data)}
	b, _ := json.Marshal(pin)
	info, err := tables.ImportTable(root, path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return info.ID
}
func near(t *testing.T, x *float64, want float64) {
	t.Helper()
	if x == nil || math.IsNaN(*x) || math.Abs(*x-want) > 1e-10 {
		if x == nil {
			t.Fatalf("expected %g, got null", want)
		}
		t.Fatalf("expected %g, got %g", want, *x)
	}
}

func TestStatsAndPartitions(t *testing.T) {
	root := t.TempDir()
	a := install(t, root, []byte("x,y,k,active\n0,4,01,t\n1,2,01,t\n,33,01,t\n-999,0,01,t\n2,1,,t\n"), "csv")
	b := install(t, root, []byte("active,k,y,x\nt,01,0,2\nt,01,,3\nt,01,2,1e9\nt,1,1,2\nf,1,2,9\n"), "csv")
	q := StatsRequest{Source: Source{TableIDs: []string{a, b}, Filters: map[string]string{"active": "t"}, MissingValues: []string{"-999"}, Limit: 1}, GroupBy: []string{"k"}, Value: "x", CorrelateWith: "y", Percentiles: []float64{25, 75, 100}}
	res, err := Analyze(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	if res.Scope.Rows != 10 || res.Selected != 8 || res.Filtered != 1 || res.MissingKey != 1 || res.TotalRows != 2 || *res.NextOffset != 1 {
		t.Fatal(res)
	}
	x := res.Rows[0]
	if x.Group[0] != "01" || x.Valid != 4 || x.Missing != 2 || x.Invalid != 1 || x.Zeros != 1 || x.PairCount != 3 {
		t.Fatal(x)
	}
	near(t, x.Median, 1.5)
	near(t, x.Mean, 1.5)
	near(t, x.Stddev, math.Sqrt(5./3))
	near(t, x.Correlation, -1)
	if x.Percentiles[0].Value != .75 || x.Percentiles[1].Value != 2.25 || x.Percentiles[2].Value != 3 {
		t.Fatal(x.Percentiles)
	}
	digest := res.ResultSHA256
	res.ResultSHA256 = ""
	raw, _ := json.Marshal(res)
	if digest != snapshot.Hash(raw) {
		t.Fatal("receipt mismatch")
	}
	q.Offset = 1
	next, err := Analyze(t.Context(), root, q)
	if err != nil || next.Rows[0].Stddev != nil || next.Rows[0].Correlation != nil || next.NextOffset != nil || next.ResultSHA256 == digest {
		t.Fatal(next, err)
	}
}

func TestParquetMissingAndLevels(t *testing.T) {
	root := t.TempDir()
	type obs struct {
		Key   *string  `parquet:"k,optional"`
		Value *float64 `parquet:"x,optional"`
	}
	k := "01"
	var buf bytes.Buffer
	if err := parquet.Write(&buf, []obs{{&k, ref(1)}, {&k, nil}, {&k, ref(3)}, {nil, ref(8)}}); err != nil {
		t.Fatal(err)
	}
	id := install(t, root, buf.Bytes(), "parquet")
	res, err := Analyze(t.Context(), root, StatsRequest{Source: Source{TableID: id}, GroupBy: []string{"k"}, Value: "x"})
	if err != nil || res.MissingKey != 1 || res.Rows[0].Missing != 1 {
		t.Fatal(res, err)
	}
	near(t, res.Rows[0].Mean, 2)
}

func TestPivotRatesAndCompare(t *testing.T) {
	root := t.TempDir()
	id := install(t, root, []byte("city,y,x,d\nA,2023,1,5\nA,2023,1,3\nA,2024,2,4\nB,2024,8,0\nC,2023,0,2\nC,2024,3,-2\nD,2023,,4\n"), "csv")
	source := Source{TableID: id}
	rate := Measure{Value: "x", Metric: "rate", Denominator: "d", Additive: true}
	p := PivotRequest{Source: source, Row: "city", Column: "y", Measure: rate}
	result, err := Pivot(t.Context(), root, p)
	if err != nil {
		t.Fatal(err)
	}
	near(t, result.Rows[0].Cells[0].Value, .25)
	if result.Rows[1].Cells[0].Value != nil || result.Rows[1].Cells[1].Value != nil || result.Rows[2].Cells[1].Invalid != 1 || result.Rows[3].Cells[0].Missing != 1 {
		t.Fatal(result.Rows)
	}
	p.Measure = Measure{Metric: "sum", Value: "x", Additive: true}
	p.RowShare = true
	result, err = Pivot(t.Context(), root, p)
	if err != nil {
		t.Fatal(err)
	}
	near(t, result.Rows[0].Cells[0].Share, 50)
	near(t, result.Rows[2].Cells[0].Share, 0)
	q := CompareRequest{Source: source, Measure: rate, GroupBy: []string{"city"}, Baseline: map[string]string{"y": "2023"}, Comparison: map[string]string{"y": "2024"}}
	comp, err := Compare(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	near(t, comp.Rows[0].Difference, .25)
	near(t, comp.Rows[0].PercentChange, 100)
	if comp.Rows[1].Difference != nil || comp.Rows[2].Comparison != nil {
		t.Fatal(comp.Rows)
	}
	q.Measure = Measure{Value: "x"}
	comp, err = Compare(t.Context(), root, q)
	if err != nil || comp.Rows[2].PercentChange != nil {
		t.Fatal(comp, err)
	}
	near(t, comp.Rows[2].Difference, 3)
	q.Baseline = map[string]string{"city": "A"}
	if _, err := Compare(t.Context(), root, q); err == nil {
		t.Fatal("ambiguous overlapping groups")
	}
	q.Baseline = nil
	q.Comparison = nil
	q.Time = "y"
	q.BaselineWindow = &Window{"2023", "2024"}
	q.ComparisonWindow = &Window{"2024", "2025"}
	comp, err = Compare(t.Context(), root, q)
	if err != nil || comp.Selected != 7 {
		t.Fatal(comp, err)
	}
	near(t, comp.Rows[0].Difference, 1)
	q.ComparisonWindow.Start = "2023-12"
	if _, err := Compare(t.Context(), root, q); err == nil {
		t.Fatal("ambiguous overlapping periods")
	}
}

func TestSeriesDST(t *testing.T) {
	root := t.TempDir()
	id := install(t, root, []byte("t,x\n2024-10-27T02:05:00+02:00,1\n2024-10-27T02:06:00+01:00,3\n20241027020000,88\n2024-10-27,99\n2024-10-27T02:00:00-00:00,0\n2024-03-31T02:59:59,1\n2024-10-28T00:00:00,5\n"), "csv")
	q := SeriesRequest{Source: Source{TableID: id}, Measure: Measure{Value: "x"}, Time: "t", Grain: "hour", Season: "hour", Start: "2024-10-27", End: "2024-10-28", Timezone: "Europe/Madrid"}
	got, err := Series(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalRows != 25 || got.Analysis.Observed != 2 || got.Analysis.Gaps != 23 || got.Outside != 1 || got.InvalidTime != 4 || len(got.Analysis.Season) != 24 || got.Rows[2].Period == got.Rows[3].Period {
		t.Fatal(got)
	}
	near(t, got.Analysis.Season[2].Mean, 2)
	near(t, got.Analysis.Slope, 2)
	near(t, got.Analysis.Intercept, -3)
	q.Start = "2024-03-31"
	q.End = "2024-04-01"
	spring, err := Series(t.Context(), root, q)
	if err != nil || spring.TotalRows != 23 || spring.Analysis.Observed != 0 || spring.Analysis.LongestGap != 23 || spring.Analysis.Slope != nil {
		t.Fatal(spring, err)
	}
	q.End = "2024-04-01T00:01:00Z"
	if _, err := Series(t.Context(), root, q); err == nil {
		t.Fatal("unaligned boundary")
	}
}

func TestGapAwareTrendAndAnomalies(t *testing.T) {
	root := t.TempDir()
	id := install(t, root, []byte("t,x\n2024-02-28,1\n2024-03-01,3\n2024-03-02,\n2024-03-03,5\n"), "csv")
	q := SeriesRequest{Source: Source{TableID: id}, Measure: Measure{Value: "x"}, Time: "t", Grain: "day"}
	series, err := Series(t.Context(), root, q)
	if err != nil || series.TotalRows != 5 || series.Analysis.Gaps != 2 || series.Analysis.NoRows != 1 || series.Rows[3].Missing != 1 || series.Rows[3].Value != nil {
		t.Fatal(series, err)
	}
	near(t, series.Analysis.Slope, 1)
	near(t, series.Analysis.R2, 1)
	q.TableID = install(t, root, []byte("t,x\n2024-01-01,1\n2024-01-02,1\n2024-01-03,2\n2024-01-04,1\n2024-01-05,2\n2024-01-06,2\n2024-01-07,2\n2024-01-08,20\n"), "csv")
	q.Offset = 7
	got, err := Series(t.Context(), root, q)
	if err != nil || !got.Rows[0].Anomaly || got.Analysis.Anomalies != 1 || got.Analysis.Observed != 8 {
		t.Fatal(got, err)
	}
	q.Start = "1900"
	q.End = "2025"
	if _, err := Series(t.Context(), root, q); err == nil {
		t.Fatal("unbounded empty range accepted")
	}
}

func TestSchemasAndGuards(t *testing.T) {
	root := t.TempDir()
	id := install(t, root, []byte("x,y,t\n0,1,2024\n1,2,2025\n"), "csv")
	args := map[string]string{
		"analyze_table":  `{"value":"x","correlate_with":"y"}`,
		"compare_groups": `{"time":"t","value":"x","baseline_window":{"start":"2024","end":"2025"},"comparison_window":{"start":"2025","end":"2026"}}`,
		"pivot_table":    `{"row":"x","column":"t","metric":"rows"}`,
		"analyze_series": `{"time":"t","grain":"month","value":"x","start":"2024","end":"2025"}`,
	}
	for _, tool := range Tools() {
		input := []byte(`{"table_id":"` + id + `",` + args[tool.Name][1:])
		answer, err := tool.Run(root, input)
		if err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
		b, _ := json.Marshal(answer)
		var decoded any
		if err = json.Unmarshal(b, &decoded); err != nil {
			t.Fatal(err)
		}
		check, err := tool.Output.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = check.Validate(decoded); err != nil {
			t.Fatal(tool.Name, err)
		}
		if _, err = tool.Run(root, []byte(`{"table_id":"`+id+`","path":"not-an-option"}`)); err == nil {
			t.Fatal("extra argument accepted")
		}
	}
	source := Source{TableID: id}
	for _, q := range []StatsRequest{
		{Source: source, Value: "bad"},
		{Source: source, Value: "x", Percentiles: []float64{-2}},
		{Source: source, Value: "x", GroupBy: []string{"t", "t"}},
	} {
		if _, err := Analyze(t.Context(), root, q); err == nil {
			t.Fatal(q)
		}
	}
	for _, m := range []Measure{{Value: "x", Metric: "sum"}, {Value: "x", Metric: "rate", Denominator: "x", Additive: true}, {Metric: "rows", Value: "x"}} {
		if _, err := Pivot(t.Context(), root, PivotRequest{Source: source, Measure: m, Row: "y", Column: "t"}); err == nil {
			t.Fatal(m)
		}
	}
	q := StatsRequest{Source: source, Value: "x"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Analyze(ctx, root, q); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	path := filepath.Join(root, tables.TableDir, id, "source")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x,y,t\n0,1,2024\n2,2,2025\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if res, err := Analyze(t.Context(), root, q); err == nil || !strings.Contains(err.Error(), "digest_mismatch") || res.ResultSHA256 != "" {
		t.Fatal(res, err)
	}
}

func TestCSVParquetParity(t *testing.T) {
	root := t.TempDir()
	csvID := install(t, root, []byte("k,x,t\n01,3.5,2024-01\n01,0,2024-02\n01,,2024-03\n02,1,2024-01\n02,4,2024-03\n"), "csv")
	type row struct {
		Key  string   `parquet:"k"`
		X    *float64 `parquet:"x,optional"`
		Time string   `parquet:"t"`
	}
	var buf bytes.Buffer
	if err := parquet.Write(&buf, []row{{"01", ref(3.5), "2024-01"}, {"01", ref(0), "2024-02"}, {"01", nil, "2024-03"}, {"02", ref(1), "2024-01"}, {"02", ref(4), "2024-03"}}); err != nil {
		t.Fatal(err)
	}
	pqID := install(t, root, buf.Bytes(), "parquet")
	args := map[string]string{
		"analyze_table":  `"value":"x","group_by":["k"]`,
		"pivot_table":    `"row":"k","column":"t","value":"x","metric":"sum","additive":true,"row_share":true`,
		"analyze_series": `"time":"t","grain":"month","season":"month","value":"x"`,
		"compare_groups": `"baseline":{"k":"01"},"comparison":{"k":"02"},"group_by":["t"],"value":"x"`,
	}
	for _, tool := range Tools() {
		run := func(id string) []byte {
			t.Helper()
			res, err := tool.Run(root, []byte(`{"table_id":"`+id+`",`+args[tool.Name]+`}`))
			if err != nil {
				t.Fatalf("%s: %v", tool.Name, err)
			}
			buf, err := json.Marshal(res)
			if err != nil {
				t.Fatal(err)
			}
			var v map[string]json.RawMessage
			if err := json.Unmarshal(buf, &v); err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{"scope", "request", "result_sha256"} {
				delete(v, k)
			}
			buf, err = json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			return buf
		}
		c, p := run(csvID), run(pqID)
		if !bytes.Equal(c, p) {
			t.Errorf("%s CSV vs Parquet mismatch\n%s\n%s", tool.Name, c, p)
		}
	}
}

func TestColumnBudgetAndMissingClock(t *testing.T) {
	root := t.TempDir()
	var csv strings.Builder
	csv.WriteString("k,t\n")
	for i := range 65 {
		csv.WriteString(strings.Repeat("x", i+1) + ",2024-01-01T10:00:00\n")
	}
	source := Source{TableID: install(t, root, []byte(csv.String()), "csv")}
	count := Measure{Metric: "rows"}
	if v, err := Pivot(t.Context(), root, PivotRequest{Source: source, Row: "t", Column: "k", Measure: count}); err == nil || !strings.Contains(err.Error(), "budget_exceeded") || len(v.Rows) > 0 {
		t.Fatal(v, err)
	}
	q := SeriesRequest{Source: source, Time: "t", Grain: "hour", Measure: count}
	if v, err := Series(t.Context(), root, q); err != nil || v.InvalidTime != 65 || len(v.Rows) > 0 {
		t.Fatal(v, err)
	}
	q.Timezone = "UTC"
	v, err := Series(t.Context(), root, q)
	if err != nil || v.InvalidTime != 0 || len(v.Rows) != 1 {
		t.Fatal(v, err)
	}
	near(t, v.Rows[0].Value, 65)
}
