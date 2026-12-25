package factors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

func install(t *testing.T, root, id, format string, data []byte) string {
	t.Helper()
	pin := tables.TablePin{DatasetID: id, Format: format, AccessDate: "2024-01-01", URL: "https://example.org/" + id, SHA256: snapshot.Hash(data)}
	file := filepath.Join(t.TempDir(), "data")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(pin)
	if err != nil {
		t.Fatal(err)
	}
	info, err := tables.ImportTable(root, file, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return info.ID
}
func daily(t *testing.T, root string) Request {
	t.Helper()
	target := install(t, root, "target", "csv", []byte("t,y\n2024-01-01,0\n2024-01-02,5\n2024-01-03,7\n2024-01-04,10\n2024-01-05,9\n2024-01-06,13\n2024-01-07,16\n2024-01-08,15\n"))
	measures := install(t, root, "other", "csv", []byte(`day,x,constant,sensorID,station_id,area,comment
2024-01-01,0,0.1,1,1,N,s
2024-01-02,2,0.1,1,1,N,r
2024-01-03,5,0.1,1,1,N,y
2024-01-03,5,0.1,2,2,N,y
2024-01-03,5,0.1,3,3,N,y
2024-01-04,4,0.1,1,1,N,y
2024-01-05,8,0.1,1,1,N,y
2024-01-06,11,0.1,1,1,N,y
2024-01-07,10,0.1,1,1,N,y
2024-01-08,16,0.1,1,1,N,y
2024-01-08,42,1.1,1,1,S,y
2024-01-09,17,0.1,1,1,N,y
2024-01,999,1.1,1,1,N,y
`))
	return Request{Target: Input{TableID: target, Time: "t", Value: "y"}, Candidates: []Input{{TableID: measures, Time: "day", Filters: map[string]string{"area": "N"}}}, Start: "2024-01-01", End: "2024-01-09", Timezone: "UTC", Grain: "day", Lags: []int{-1, 0, 1}, MinPairs: 3}
}

func run(t *testing.T, root string, q Request) Result {
	t.Helper()
	tool := Tools()[0]
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	result, err := tool.Run(root, raw)
	if err != nil {
		t.Fatalf("tool failed: %v", err)
	}
	out := result.(Result)
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var check map[string]any
	if err = json.Unmarshal(b, &check); err != nil {
		t.Fatal(err)
	}
	schema, err := tool.Output.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(check); err != nil {
		t.Fatal(err)
	}
	return out
}
func TestAutomaticScreenAndRepeatedCalls(t *testing.T) {
	root := t.TempDir()
	q := daily(t, root)
	out := run(t, root, q)
	if out.TotalRows != 6 || out.Ranked != 2 || len(out.Candidates) != 1 || out.Target.Series[0].Zeros != 1 {
		t.Fatal(out)
	}
	c := out.Candidates[0]
	if len(c.Series) != 2 || len(c.Excluded) != 3 || c.Selected != 10 || c.Filtered != 1 || c.InvalidTime != 1 || c.Outside != 1 || !c.SameHost || c.Shared != "" || c.Series[0].Observed != 8 {
		t.Fatal(c)
	}
	best := out.Rows[0]
	if best.Field != "x" || best.Lag != 1 || best.Pairs != 6 || best.Possible != 6 || best.First != "2024-01-03" || best.Last != "2024-01-08" || best.Status != "ranked" || *best.Rank != 1 || math.Abs(*best.Correlation-1) > 1e-12 {
		t.Fatal(best)
	}
	control := out.Rows[2]
	if control.Lag != -1 || control.Status != "negative_lag_control" || control.Correlation == nil || control.Rank != nil {
		t.Fatal(control)
	}
	for _, r := range out.Rows[3:] {
		if r.Status != "constant_candidate" || r.Rank != nil || r.Correlation != nil {
			t.Fatal(r)
		}
	}
	if run(t, root, q).ResultSHA256 != out.ResultSHA256 {
		t.Fatal("unstable screen")
	}
	digest := out.ResultSHA256
	out.ResultSHA256 = ""
	raw, _ := json.Marshal(out)
	if snapshot.Hash(raw) != digest {
		t.Fatal("incorrect digest")
	}
	q.Limit = 1
	page := run(t, root, q)
	if len(page.Rows) != 1 || *page.NextOffset != 1 || page.TotalRows != 6 || page.ResultSHA256 == digest {
		t.Fatal(page)
	}
	q.Offset = *page.NextOffset
	if next := run(t, root, q); *next.Rows[0].Rank != 2 {
		t.Fatal(next)
	}
	q.Offset = 6
	if tail := run(t, root, q); tail.NextOffset != nil || len(tail.Rows) != 0 {
		t.Fatal(tail)
	}
}

func TestGapsSumsAndLevels(t *testing.T) {
	root := t.TempDir()
	q := daily(t, root)
	id := install(t, root, "third", "csv", []byte("t,x\n2024-01-01,2\n2024-01-02,5\n2024-01-03,2\n2024-01-04,3\n2024-01-04,-999\n2024-01-06,4\n2024-01-07,3\n2024-01-08,-1\n2024-01-08,bad\n"))
	q.Candidates = []Input{{TableID: id, Time: "t", Value: "x", MissingValues: []string{"-999"}}}
	q.Lags = nil
	out := run(t, root, q)
	if r := out.Rows[0]; r.Pairs != 5 || r.Possible != 7 {
		t.Fatal(r)
	}
	c := out.Candidates[0].Series[0]
	if c.Gaps != 1 || c.Valid != 7 || c.Missing != 1 || c.Invalid != 1 || c.Changes != 5 {
		t.Fatal(c)
	}
	q.Basis = "levels"
	if r := run(t, root, q).Rows[0]; r.Pairs != 6 || math.Abs(*r.Correlation-1) > 1e-12 {
		t.Fatal(r)
	}
	q.Candidates[0].Metric = "sum"
	q.Candidates[0].Additive = true
	q.Basis = "changes"
	q.MinPairs = 4
	a := run(t, root, q)
	if r := a.Rows[0]; r.Pairs != 3 || r.Correlation != nil || r.Status != "insufficient_pairs" || a.Candidates[0].Series[0].Gaps != 3 {
		t.Fatal(a)
	}
	q.Candidates[0] = Input{TableID: id, Time: "t", Metric: "rows"}
	q.Target.Metric, q.Target.Value = "rows", ""
	if r := run(t, root, q).Rows[0]; r.Status != "constant_target" || r.Pairs != 5 || r.Correlation != nil {
		t.Fatal(r)
	}
}

func TestSharedInputsAndDuplicateSeries(t *testing.T) {
	root := t.TempDir()
	q := daily(t, root)
	q.Target = q.Candidates[0]
	q.Target.Value = "x"
	q.Candidates[0].Metric = "rows"
	q.Lags = []int{0}
	out := run(t, root, q)
	if out.Candidates[0].Shared != "same_bytes" || out.Rows[0].Status != "shared_input" || out.Rows[0].Rank != nil || out.Ranked != 0 {
		t.Fatal(out)
	}
	if shared(tables.TablePin{SHA256: "a", DatasetID: "D"}, tables.TablePin{SHA256: "b", DatasetID: "D"}) != "same_dataset" || shared(tables.TablePin{SHA256: "a", DatasetID: "A", URL: "u"}, tables.TablePin{SHA256: "b", DatasetID: "B", URL: "u"}) != "same_url" {
		t.Fatal("pin relationship")
	}
	q.Candidates[0] = q.Target
	if _, err := Find(t.Context(), root, q); err == nil {
		t.Fatal("target compared to itself")
	}
}

func TestDSTAndParquet(t *testing.T) {
	root := t.TempDir()
	type obs struct {
		Time  string  `parquet:"at"`
		Value float64 `parquet:"reading"`
	}
	var data bytes.Buffer
	if err := parquet.Write(&data, []obs{
		{"2024-10-27T01:00:00+02:00", 0},
		{"2024-10-27T02:00:00+02:00", 1},
		{"2024-10-27T02:00:00+01:00", 3},
		{"2024-10-27T03:00:00+01:00", 6},
		{"20241027021500", 999},
		{"2024-10-27T02:17:00-00:00", 999},
	}); err != nil {
		t.Fatal(err)
	}
	target := install(t, root, "target", "parquet", data.Bytes())
	factor := install(t, root, "other", "csv", []byte("at,v\n2024-10-26T23:00:00Z,6\n2024-10-27T00:00:00Z,5\n2024-10-27T01:00:00Z,3\n2024-10-27T02:00:00Z,0\n"))
	q := Request{Target: Input{TableID: target, Time: "at", Value: "reading"}, Candidates: []Input{{TableID: factor, Time: "at", Value: "v"}}, Grain: "hour", Timezone: "Europe/Madrid", Start: "2024-10-27", End: "2024-10-28", MinPairs: 3}
	res := run(t, root, q)
	if res.Periods != 25 || res.Target.InvalidTime != 2 || res.Target.Series[0].Observed != 4 || res.Rows[0].Pairs != 3 || math.Abs(*res.Rows[0].Correlation+1) > 1e-12 {
		t.Fatal(res)
	}
	q.Start, q.End = "2024-03-31", "2024-04-01"
	spring := run(t, root, q)
	if spring.Periods != 23 || spring.Rows[0].Status != "insufficient_pairs" || spring.Rows[0].Pairs != 0 {
		t.Fatal(spring)
	}
}

func TestLimitsAndIntegrity(t *testing.T) {
	root := t.TempDir()
	q := daily(t, root)
	for _, change := range []func(*Request){
		func(x *Request) { x.Timezone = "" },
		func(x *Request) { x.Timezone = "bad" },
		func(x *Request) { x.Start = "2024-01-01T04:30:00Z" },
		func(x *Request) { x.Start = x.End },
		func(x *Request) { x.Grain = "minute" },
		func(x *Request) { x.Start = "0001-01-01" },
		func(x *Request) { x.Basis = "season" },
		func(x *Request) { x.MinPairs = 2 },
		func(x *Request) { x.Candidates = nil },
		func(x *Request) { x.Lags = []int{1, 1} },
		func(x *Request) { x.Lags = []int{169} },
		func(x *Request) { x.Target.Value = "" },
		func(x *Request) { x.Target.Metric = "sum" },
		func(x *Request) { x.Target.Metric = "rows" },
		func(x *Request) { x.Target.Time = "missing" },
		func(x *Request) { x.Target.Value = x.Target.Time },
		func(x *Request) { x.Target.Filters = map[string]string{"no": "1"} },
		func(x *Request) { x.Target.MissingValues = []string{"a", "a"} },
		func(x *Request) { x.Target.TableID = "../store" },
		func(x *Request) { x.Target.Metric = "median" },
		func(x *Request) { x.Target.Value = "absent" },
		func(x *Request) {
			x.Candidates = append(x.Candidates, x.Candidates[0])
			x.Candidates[1].Value = "x"
		},
	} {
		trial := q
		change(&trial)
		if _, err := Find(t.Context(), root, trial); err == nil {
			t.Fatalf("bad query accepted: %+v", trial)
		}
	}
	tool := Tools()[0]
	b, _ := json.Marshal(q)
	for _, raw := range []string{
		strings.Replace(string(b), `"value":"y"`, `"value":"y","value":"override"`, 1),
		strings.Replace(string(b), `"min_pairs":3`, `"min_pairs":0`, 1),
		strings.Replace(string(b), `"day","filters"`, `"day","extra":0,"filters"`, 1),
	} {
		if _, err := tool.Run(root, []byte(raw)); err == nil {
			t.Fatal("accepted malformed input", raw)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Find(ctx, root, q); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var header, row strings.Builder
	for i := range maxFields + 1 {
		fmt.Fprintf(&header, ",v%d", i)
		row.WriteString(",1")
	}
	wide := install(t, root, "wide", "csv", []byte("t"+header.String()+"\n2024-01-01"+row.String()+"\n"))
	limit := q
	limit.Candidates = []Input{{TableID: wide, Time: "t"}}
	if _, err := Find(t.Context(), root, limit); err == nil || !strings.Contains(err.Error(), "budget_exceeded") {
		t.Fatal("unbounded automatic projection", err)
	}
	path := filepath.Join(root, tables.TableDir, q.Candidates[0].TableID, "source")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-2] ^= 1
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var se *snapshot.Error
	if bad, err := Find(t.Context(), root, q); !errors.As(err, &se) || se.Code != "digest_mismatch" || bad.ResultSHA256 != "" || len(bad.Rows) != 0 {
		t.Fatal("accepted corrupted data", err)
	}
}

func TestSeveralInputsAndUnknownCoverage(t *testing.T) {
	root := t.TempDir()
	q := daily(t, root)
	outside := install(t, root, "outside", "csv", []byte("t,val\n2025-01-02,0\n"))
	q.Candidates = append(q.Candidates, Input{TableID: outside, Time: "t"}, Input{TableID: outside, Time: "t", Value: "val"})
	out := run(t, root, q)
	if len(out.Candidates) != 3 || out.TotalRows != 9 || out.Ranked != 2 || out.Candidates[1].Excluded[0].Reason != "no_observed_values" {
		t.Fatal(out)
	}
	for _, item := range out.Rows[6:] {
		if item.Candidate != 2 || item.Status != "insufficient_pairs" || item.Pairs != 0 || item.First != "" || item.Last != "" {
			t.Fatal(item)
		}
	}
	q.Candidates = []Input{{TableID: outside, Time: "t", Value: "val"}, {TableID: outside, Time: "t", Value: "val", Filters: map[string]string{}}}
	if _, err := Find(t.Context(), root, q); err == nil {
		t.Fatal("empty filters bypassed duplicate check")
	}
}

func TestGrainAndLagDirection(t *testing.T) {
	root := t.TempDir()
	q := daily(t, root)
	// At lag +1 the candidate changes precede the target by exactly one day.
	q.Lags = []int{1}
	q.Candidates[0].Value = "x"
	pre := run(t, root, q)
	before := pre.Rows[0]
	if *before.Rank != 1 || before.Lag != 1 || before.Pairs != 6 || math.Abs(*before.Correlation-1) > 1e-12 {
		t.Fatal(before)
	}
	q.Target, q.Candidates[0] = q.Candidates[0], q.Target
	q.Lags = []int{-1}
	after := run(t, root, q).Rows[0]
	if after.Rank != nil || after.Status != "negative_lag_control" || after.Pairs != before.Pairs || math.Abs(*before.Correlation-*after.Correlation) > 1e-12 {
		t.Fatal(after)
	}
	q.Grain = "month"
	q.End = "2024-05-01"
	monthly := run(t, root, q)
	if monthly.Periods != 4 || monthly.Rows[0].Pairs != 0 || monthly.Rows[0].Possible != 2 || monthly.Target.Series[0].Observed != 1 {
		t.Fatal(monthly)
	}
}
