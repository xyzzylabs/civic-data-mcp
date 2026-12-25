package portaljoin

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func batchPair(a, b *BatchCapture, q Request) Request {
	q.Left = Input{CaptureIDs: []string{a.id}}
	q.Right = Input{CaptureIDs: []string{b.id}}
	return q
}

func TestBatchPreparedParity(t *testing.T) {
	a := sample(Row{"ine": "08019", "lat": 41.2, "lon": 1.1, "timestamp": "2024-10-27T02:05:00+02:00"},
		Row{"ine": "08019", "lat": 41.2, "lon": 1.1, "timestamp": "2024-10-27T02:05:00+01:00"},
		Row{"ine": "08019", "lat": nil, "lon": nil, "timestamp": "2024-10-26T23:10:00Z"},
		Row{"ine": "08017", "lat": 41.2, "lon": 2.0, "timestamp": "bad"})
	b := sample(Row{"ine6": "080193", "lat": 41.2, "lon": 1.101, "timestamp": "2024-10-27T00:45:00Z"},
		Row{"ine6": "080161", "lat": 41.2, "lon": 1.1, "timestamp": "2024-10-27T01:45:00Z"},
		Row{"ine6": "080172", "lat": 41.2, "lon": 1.1001, "timestamp": "2023-10-26T20:45:00Z"})
	a.scope.Portal, b.scope.Portal = "barcelona", "generalitat"
	a.scope.DatasetID, b.scope.DatasetID = "left", "right"
	b.scope.Complete = false
	a.scope.Pages = []PageInfo{{Sources: []portals.Source{{SHA256: snapshot.Hash([]byte("common"))}}}}
	b.scope.Pages = a.scope.Pages
	p := sample(Row{"geometry": "SRID=4326;" + areaSquare, "year": 2024}, Row{"geometry": "SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))", "year": 2023})
	x, y, z := newBatchCapture("a", a, 10), newBatchCapture("b", b, 10), newBatchCapture("p", p, 10)
	check := func(l, r *BatchCapture, q Request) {
		t.Helper()
		q = batchPair(l, r, q)
		result := runJoin(t, l.table, r.table, q, "")
		var c CompatibilityResult
		c.measured(result)
		want := BatchResult{Status: c.Status, Partial: *c.Partial, SharedSource: c.SharedSource, TotalPairs: *c.TotalPairs, LeftEligible: c.Left.EligibleRows, RightEligible: c.Right.EligibleRows, LeftMatched: c.Left.MatchedRows, RightMatched: c.Right.MatchedRows, Cardinality: c.Cardinality}
		got, err := l.Check(t.Context(), r, q)
		if err != nil || got != want {
			t.Fatalf("request %+v got %+v err %v want %+v", q, got, err, want)
		}
	}
	for _, grain := range []string{"hour", "day", "quarter", "year", "month", "semester", ""} {
		for _, q := range []Request{{Grain: grain, PairRadiusM: 1}, {Grain: grain, PairRadiusM: 1000}, {Grain: grain, SameMunicipality: true}, {Grain: grain, SameMunicipality: true, PairRadiusM: 200}} {
			check(x, y, q)
			check(y, x, q)
		}
		if grain != "" {
			check(x, y, Request{Grain: grain})
			check(x, y, Request{Grain: grain, Timezone: "UTC"})
		}
	}
	check(x, z, Request{SpatialPredicate: "intersects"})
	check(z, x, Request{SpatialPredicate: "intersects", Grain: "year"})
	check(z, newBatchCapture("z2", p, 10), Request{SpatialPredicate: "intersects"})
}

func TestBatchGuardrails(t *testing.T) {
	a := sample(Row{"any": 2024, "lat": 41.2, "lon": 2.2})
	a.scope.Portal = "generalitat"
	a.scope.DatasetID = "8aaj-ypcb"
	b := sample(Row{"year": 2024, "lat": 41.2, "lon": 2.2})
	b.scope.Complete = false
	x, y := newBatchCapture("x", a, 100), newBatchCapture("y", b, 100)
	for _, tc := range []struct {
		q      Request
		status string
	}{
		{Request{Grain: "year"}, "needs_review"},
		{Request{Grain: "day"}, "insufficient_precision"},
		{Request{PairRadiusM: 1}, "matched"},
		{Request{PairRadiusM: 1, RequireComplete: true}, "partial_query"},
		{Request{SameMunicipality: true}, "needs_review"},
	} {
		got, err := x.Check(t.Context(), y, batchPair(x, y, tc.q))
		if err != nil || got.Status != tc.status {
			t.Fatalf("got %+v %v want %s", got, err, tc.status)
		}
	}
	valid := batchPair(x, y, Request{PairRadiusM: 1})
	for _, mutate := range []func(*Request){
		func(q *Request) { q.Left.CaptureIDs = []string{"wrong"} },
		func(q *Request) { q.Right.CaptureIDs = []string{"y", "extra"} },
		func(q *Request) { q.Left.TableID = "table" },
		func(q *Request) { q.PairRadiusM = math.NaN() },
		func(q *Request) { q.PairRadiusM = 10001 },
		func(q *Request) { q.IncludeIntersection = true },
		func(q *Request) { q.Left.TimeFields = []string{"any"} },
		func(q *Request) { q.Offset = 1 },
		func(q *Request) { q.StreamLeft = true },
		func(q *Request) { q.DiskIndex = true },
		func(q *Request) { q.UniquePairs = true },
	} {
		q := valid
		mutate(&q)
		if _, err := x.Check(t.Context(), y, q); err == nil {
			t.Fatal("unexpected success", q)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := x.Check(ctx, y, valid); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	y.bytes = byteLimit
	if _, err := x.Check(t.Context(), y, valid); err == nil {
		t.Fatal("combined budget bypassed")
	}
	if _, err := PrepareCapture(t.Context(), t.TempDir(), "../escape"); err == nil {
		t.Fatal("invalid capture id accepted")
	}
}

func TestBatchIdentityAndConcurrentUse(t *testing.T) {
	p := sample(Row{"year": 2024})
	p.scope.Portal, p.scope.DatasetID = "idescat", "abc/1/2/mun"
	p.scope.Query = portals.Request{Portal: "idescat", DatasetID: p.scope.DatasetID}
	x := newBatchCapture("x", p, 10)
	if !x.Matches("idescat", "abc/1/2", 1) || !x.Matches("idescat", "abc/1/2/mun", 1) || x.Matches("idescat", "abc/1", 1) || x.Matches("barcelona", "abc/1/2", 1) || x.Matches("idescat", "abc/1/2", 0) {
		t.Fatal("wrong catalog identity")
	}
	a := newBatchCapture("a", sample(Row{"year": 2024}), 10)
	b := newBatchCapture("b", sample(Row{"year": 2024}, Row{"year": 2024}), 10)
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			l, r := a, b
			if i%2 == 1 {
				l, r = b, a
			}
			v, err := l.Check(t.Context(), r, batchPair(l, r, Request{Grain: "year"}))
			if err != nil || v.TotalPairs != 2 {
				t.Error(v, err)
			}
		})
	}
	wg.Wait()
}

func TestBatchRealCaptureParity(t *testing.T) {
	dir := os.Getenv("CIVIC_BULK_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_BULK_AUDIT to replay saved Girona and Barcelona pages")
	}
	store := filepath.Join(dir, "store")
	for _, name := range []string{"live", "girona"} {
		raw, err := os.ReadFile(filepath.Join(dir, "requests", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var source Request
		if err = json.Unmarshal(raw, &source); err != nil {
			t.Fatal(err)
		}
		a, err := PrepareCapture(t.Context(), store, source.Left.CaptureIDs[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := PrepareCapture(t.Context(), store, source.Right.CaptureIDs[0])
		if err != nil {
			t.Fatal(err)
		}
		q := batchPair(a, b, Request{SpatialPredicate: "intersects"})
		got, err := a.Check(t.Context(), b, q)
		if err != nil {
			t.Fatal(err)
		}
		want, err := CheckCompatibility(t.Context(), store, CompatibilityRequest{Mode: "exact", Request: q})
		if err != nil || want.Status != got.Status || *want.TotalPairs != got.TotalPairs || *want.Partial != got.Partial || got.LeftMatched != want.Left.MatchedRows || got.RightMatched != want.Right.MatchedRows || got.Cardinality != want.Cardinality || got.SharedSource != want.SharedSource {
			t.Fatalf("%s got %+v expected %+v err %v", name, got, want, err)
		}
		t.Log(name, got.TotalPairs, got.Partial)
	}
}

func TestBatchSuppressionAndNoOverlap(t *testing.T) {
	a := newBatchCapture("a", idescatTable("a/1/2/mun", Row{"YEAR": "2024", "MUN": "080193", "value": 0}), 1)
	for _, tc := range []struct {
		year, code string
		value      any
		status     string
		pairs      int
	}{
		{"2024", "080193", nil, "no_eligible_rows", 0},
		{"2024", "080193", 0, "matched", 1},
		{"2024", "080194", 0, "no_overlap", 0},
		{"2023", "080193", 42, "no_overlap", 0},
	} {
		b := newBatchCapture("b", idescatTable("b/3/4/mun", Row{"YEAR": tc.year, "MUN": tc.code, "value": tc.value}), 1)
		q := batchPair(a, b, Request{Grain: "year", SameMunicipality: true})
		got, err := a.Check(t.Context(), b, q)
		if err != nil || got.Status != tc.status || got.TotalPairs != tc.pairs || got.LeftEligible != 1 {
			t.Fatal(got, err)
		}
	}
}
