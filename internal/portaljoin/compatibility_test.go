package portaljoin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func compatCSV(t *testing.T, root, name, data string, fields ...string) Input {
	t.Helper()
	return Input{TableID: installCSV(t, root, name, data, fields...).ID}
}

func checkedPair(t *testing.T, root string, q CompatibilityRequest, status string) CompatibilityResult {
	t.Helper()
	v, err := CheckCompatibility(t.Context(), root, q)
	if err != nil || v.Status != status {
		t.Fatalf("expected %s, got %+v, %v", status, v, err)
	}
	raw, err := json.Marshal(v)
	if err != nil || strings.Contains(string(raw), "RowValuePrivate") {
		t.Fatal("leaked a data value", err)
	}
	receipt := v
	receipt.ResultSHA256 = ""
	if id, err := digest(receipt); err != nil || id != v.ResultSHA256 {
		t.Fatalf("bad digest %v", err)
	}
	if v.Join == nil {
		if v.TotalPairs != nil || v.Partial != nil || v.JoinResultSHA256 != "" || v.Cardinality != "" {
			t.Fatal("reported counts for unmeasured check")
		}
	} else {
		result, err := Join(t.Context(), root, *v.Join)
		if err != nil || result.ResultSHA256 != v.JoinResultSHA256 || *v.TotalPairs != result.TotalPairs || *v.Partial != (!result.Left.Scope.Complete || !result.Right.Scope.Complete) {
			t.Fatal("non-replayable join", err)
		}
	}
	return v
}

func TestCompatibilityShapes(t *testing.T) {
	s, err := jsonschema.For[CompatibilityRequest](nil)
	if err != nil || s.Properties["left"] == nil || s.Properties["mode"] == nil || s.Properties["pair_radius_m"] == nil {
		t.Fatalf("bad input schema %#v %v", s, err)
	}
	if _, err := jsonschema.For[CompatibilityResult](nil); err != nil {
		t.Fatal(err)
	}
}

func TestCompatibilityAutomatic(t *testing.T) {
	root := t.TempDir()
	left := compatCSV(t, root, "left", "ine,year,label\n08019,2024,RowValuePrivate\n08019,2024,b\n08018,2024,c\n08019,wrong,d")
	right := compatCSV(t, root, "right", "ine6,date\n080193,2024-01-02\n080193,2024-08-03\n080181,2023-08-03")
	left.Columns = []string{"label"}
	q := CompatibilityRequest{Request: Request{Left: left, Right: right, Limit: 1, Offset: 3}}
	v := checkedPair(t, root, q, "matched")
	if v.Join.Grain != "year" || !v.Join.SameMunicipality || *v.TotalPairs != 4 || v.Cardinality != "many_to_many" || *v.MatchedBuckets != 1 || v.Left.EligibleRows != 3 || v.Left.MatchedRows != 2 || v.Left.UnmatchedRows != 1 || v.Left.Excluded["invalid_time"] != 1 || v.Right.UnmatchedRows != 1 {
		t.Fatal(v)
	}
	q.Grain = "day"
	checkedPair(t, root, q, "insufficient_precision")
	q.Grain = ""
	q.Start, q.End = "2020", "2021"
	v = checkedPair(t, root, q, "no_eligible_rows")
	if *v.TotalPairs != 0 || v.Left.EligibleRows != 0 || v.Cardinality != "" {
		t.Fatal(v)
	}
	q.Start, q.End = "", ""
	q.Right = compatCSV(t, root, "other", "ine6,date\n080193,2023-08-03\n080101,2024-01-02")
	v = checkedPair(t, root, q, "no_overlap")
	if v.Left.UnmatchedRows != 3 || v.Right.UnmatchedRows != 2 || *v.TotalPairs != 0 || v.Cardinality != "" {
		t.Fatal(v)
	}
	q.Mode = "time"
	v = checkedPair(t, root, q, "matched")
	if v.Cardinality != "many_to_one" || *v.TotalPairs != 3 || v.Join.SameMunicipality {
		t.Fatal(v)
	}
	q.Left, q.Right = q.Right, q.Left
	if v = checkedPair(t, root, q, "matched"); v.Cardinality != "one_to_many" {
		t.Fatal(v)
	}
}

func TestCompatibilitySpatial(t *testing.T) {
	root := t.TempDir()
	a := compatCSV(t, root, "a", "lat,lon,timestamp\n41.4,2.1,2024-10-27T02:10:00+02:00")
	b := compatCSV(t, root, "b", "lat,lon,timestamp\n41.4,2.1,2024-10-27T02:10:00+01:00")
	q := CompatibilityRequest{Request: Request{Left: a, Right: b}}
	checkedPair(t, root, q, "needs_radius")
	q.Mode, q.PairRadiusM = "space_time", 1
	v := checkedPair(t, root, q, "no_overlap")
	if v.Join.Grain != "hour" || v.Join.Timezone != "Europe/Madrid" {
		t.Fatal(v)
	}
	q.Timezone = "UTC"
	checkedPair(t, root, q, "no_overlap")
	q.Grain = "day"
	v = checkedPair(t, root, q, "matched")
	if v.Cardinality != "one_to_one" {
		t.Fatal(v)
	}
	q = CompatibilityRequest{Request: Request{Left: a, Right: compatCSV(t, root, "polygon", "geometry,year\n\"SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))\",2024")}}
	v = checkedPair(t, root, q, "matched")
	if v.Join.SpatialPredicate != "intersects" || v.Join.Grain != "year" {
		t.Fatal(v)
	}
}

func TestCompatibilityReview(t *testing.T) {
	root := t.TempDir()
	q := CompatibilityRequest{Request: Request{Left: compatCSV(t, root, "a", "ine,start_date,end_date\n08019,2024-01-01,2024-01-02"), Right: compatCSV(t, root, "b", "ine,year\n08019,2024")}}
	checkedPair(t, root, q, "needs_review")
	q.Mode = "municipality_time"
	q.Left.TimeFields = []string{"start_date"}
	v := checkedPair(t, root, q, "matched")
	if !v.Join.SameMunicipality || v.Join.Grain != "year" {
		t.Fatal(v)
	}
	q.Left = compatCSV(t, root, "c", "id,label\n1,a")
	q.Mode = ""
	checkedPair(t, root, q, "no_common_axis")
	q.Mode = "time"
	checkedPair(t, root, q, "needs_review")
	for _, m := range []string{"equality", "exact", "unexpected"} {
		q.Mode = m
		if _, err := CheckCompatibility(t.Context(), root, q); err == nil {
			t.Fatal("invalid mode or missing predicates accepted", m)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	q.Mode = ""
	if _, err := CheckCompatibility(ctx, root, q); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestCompatibilitySharedBytes(t *testing.T) {
	root := t.TempDir()
	data := "code,region,label\n01,A,x\n01,B,y\n1,C,z"
	a := compatCSV(t, root, "a", data, "code", "region")
	b := compatCSV(t, root, "b", data, "code")
	a.MatchFields = []string{"code"}
	b.MatchFields = []string{"code"}
	q := CompatibilityRequest{Mode: "equality", Request: Request{Left: a, Right: b}}
	v := checkedPair(t, root, q, "matched")
	if *v.TotalPairs != 5 || !v.SharedSource || v.SameDataset || v.Cardinality != "many_to_many" {
		t.Fatal(v)
	}
	source := filepath.Join(root, tableDir, a.TableID, "source")
	if err := os.Chmod(source, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(strings.ReplaceAll(data, "x", "w")), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckCompatibility(t.Context(), root, q); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
}

func TestCompatibilityCaptureCautions(t *testing.T) {
	s := Scope{Portal: "generalitat", DatasetID: "iqpi-zasj"}
	for _, tc := range []struct{ id, name string }{{"iqpi-zasj", "data_naix"}, {"8aaj-ypcb", "any"}, {"q8hv-6y23", "data_registre"}} {
		s.DatasetID = tc.id
		c := &Candidate{Fields: []string{tc.name}}
		if err := checkReviewedTime(s, c, Input{}, Request{}); err == nil {
			t.Fatal("unsafe time selected", tc)
		}
		if err := checkReviewedTime(s, c, Input{TimeFields: c.Fields}, Request{}); err != nil {
			t.Fatal("explicit choice not honored", tc)
		}
		if a := compatibilitySide(Side{Scope: s, Time: c}); len(a.Cautions) == 0 {
			t.Fatal(tc)
		}
	}
	s.DatasetID = "metd-yv3q"
	if err := checkReviewedTime(s, &Candidate{Fields: []string{"data_crema"}}, Input{}, Request{Grain: "hour"}); err == nil {
		t.Fatal("hour inferred from a date")
	}
	s = Scope{Portal: "idescat", DatasetID: "id", Query: portals.Request{Columns: []string{"MUN"}}}
	if len(compatibilitySide(Side{Scope: s}).Cautions) == 0 {
		t.Fatal("unobserved cells")
	}
	out := CompatibilityResult{}
	out.measured(Result{Left: Side{Scope: s}, Right: Side{Scope: Scope{Complete: true}}})
	if !*out.Partial || out.Status != "no_eligible_rows" {
		t.Fatal(out)
	}
}

func TestCompatibilityIdentityBeforeInference(t *testing.T) {
	root := t.TempDir()
	a := compatCSV(t, root, "left", "lat,lon\n41.4,2.1")
	b := compatCSV(t, root, "right", "lat,lon\n41.5,2.2")
	q := CompatibilityRequest{Request: Request{Left: a, Right: b, UniquePairs: true}}
	if _, err := CheckCompatibility(t.Context(), root, q); err == nil {
		t.Fatal("unverified second input")
	}
	q.UniquePairs = false
	q.IncludeIntersection = true
	if _, err := CheckCompatibility(t.Context(), root, q); err == nil {
		t.Fatal("point overlay")
	}
}
