package portaljoin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func sample(rows ...Row) table {
	return table{scope: Scope{Rows: len(rows), Complete: true}, fields: outputFields(portals.Result{Rows: rows, Datasets: []portals.Dataset{{}}}), rows: rows}
}

func runJoin(t *testing.T, l, r table, q Request, code string) Result {
	t.Helper()
	var result Result
	w, err := q.validate()
	if err == nil {
		result, err = joinTables(t.Context(), l, r, q, w)
	}
	if code == "" {
		if err != nil {
			t.Fatal(err)
		}
		hash := result.ResultSHA256
		result.ResultSHA256 = ""
		if want, err := digest(result); err != nil || hash != want {
			t.Fatal("digest mismatch")
		}
		result.ResultSHA256 = hash
	} else if e, ok := err.(*snapshot.Error); !ok || e.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
	return result
}

func TestPortalJoinCombined(t *testing.T) {
	a := sample(Row{"ine": "08019", "lat": 41.4, "lon": 2.1, "year": 2025, "station": "A"},
		Row{"ine": "08019", "lat": 41.4, "lon": 2.1, "year": 2025, "station": "B"},
		Row{"ine": "08019", "lat": 41.4, "lon": 2.1, "year": 2024},
		Row{"ine": "08019", "lat": nil, "lon": 2.1, "year": 2025},
		Row{"ine": "08019", "lat": 41.4, "lon": 2.1, "year": "bad"},
		Row{"ine": "00000", "lat": 41.4, "lon": 2.1, "year": 2025})
	a.scope.Query.Offset = 10
	a.scope.Complete = false
	b := sample(Row{"ine6": "080193", "lat": 41.4, "lon": 2.1, "date": "2025-11-30"},
		Row{"ine6": "080193", "lat": 41.4, "lon": 2.1, "date": "2025-04-03"},
		Row{"ine6": "080193", "lat": 41.5, "lon": 2.1, "date": "2025-04-03"},
		Row{"ine6": "080181", "lat": 41.4, "lon": 2.1, "date": "2025-04-03"},
		Row{"ine6": "080193", "lat": 41.4, "lon": 2.1, "date": "2026-01-01"})
	q := Request{Grain: "year", Start: "2025", End: "2026", SameMunicipality: true, PairRadiusM: 1, Limit: 2, Offset: 1, Left: Input{Columns: []string{"station"}}}
	out := runJoin(t, a, b, q, "")
	if out.TotalPairs != 4 || *out.DistinctPointPairs != 1 || *out.MatchedBuckets != 1 || *out.NextOffset != 3 || out.Left.MatchedRows != 2 || out.Right.EligibleRows != 4 || out.Right.MatchedRows != 2 || out.Left.EligibleRows != 2 {
		t.Fatal(out)
	}
	if !reflect.DeepEqual(out.Left.Excluded, map[string]int{"outside_window": 1, "missing_space": 1, "invalid_time": 1, "invalid_municipality": 1}) {
		t.Fatal(out.Left)
	}
	if m := out.Matches[0]; m.LeftOffset != 10 || m.RightOffset != 1 || m.MunicipalityCode != "08019" || *m.DistanceM != 0 || m.Bucket != "2025" || !reflect.DeepEqual(m.LeftValues, Row{"station": "A"}) || m.RightValues != nil {
		t.Fatal(m)
	}
	if again := runJoin(t, a, b, out.Request, ""); !reflect.DeepEqual(out, again) {
		t.Fatal("nondeterministic output")
	}
	q.Offset = 3
	if last := runJoin(t, a, b, q, ""); last.NextOffset != nil || last.TotalPairs != 4 || len(last.Matches) != 1 || last.ResultSHA256 == out.ResultSHA256 {
		t.Fatal(last)
	}
	q.RequireComplete = true
	runJoin(t, a, b, q, "partial_query")
	q = Request{Grain: "month"}
	runJoin(t, a, b, q, "insufficient_precision")
}

func TestPortalProfileDisambiguation(t *testing.T) {
	a := sample(Row{"start_date": "2025-02-01", "end_date": "2025-03-04", "updated_at": "2025-03-08T10:00:00Z", "lat": 41.3, "lon": 2.2, "other_lat": 41.4, "other_lon": 2.2, "ine": "08019", "ine6": "080181"})
	for _, axis := range []Axis{spatialAxis(a), temporalAxis(a, time.UTC), municipalityAxis(a)} {
		if axis.Status != "ambiguous" || axis.Selected != nil {
			t.Fatal(axis)
		}
	}
	b := sample(Row{"DATE": "2025-03-04", "lat": 41.4, "lon": 2.2, "ine": 8019})
	for _, q := range []Request{{Grain: "month"}, {PairRadiusM: 100}, {SameMunicipality: true}} {
		runJoin(t, a, b, q, "unusable_join_key")
	}
	q := Request{Grain: "month", SameMunicipality: true, PairRadiusM: 100, Left: Input{SpaceFields: []string{"other_lat", "other_lon"}, TimeFields: []string{"end_date"}, MunicipalityField: "ine"}}
	if out := runJoin(t, a, b, q, ""); out.TotalPairs != 1 || out.Matches[0].Bucket != "2025-03" {
		t.Fatal(out)
	}
	q.Left.SpaceFields = []string{"lat", "other_lon"}
	runJoin(t, a, b, q, "invalid_request")
	q.Left.SpaceFields = []string{"lat", "lon"}
	q.Left.CRS = spaceUTM
	runJoin(t, a, b, q, "invalid_request")
	a = sample(Row{"lat": 41.4, "lon": 2.2, "geometry": Row{"type": "Point", "coordinates": []any{2.2, 41.4}}})
	if axis := spatialAxis(a); axis.Status != "automatic" || axis.Selected.Kind != "lat_lon" {
		t.Fatal(axis)
	}
	a = sample(Row{"x": "2.2", "y": "41.4", "updated_at": "2025-03-04T10:00:00Z"})
	if spatialAxis(a).Status != "explicit_required" || temporalAxis(a, time.UTC).Status != "explicit_required" {
		t.Fatal("unsafe automatic selection")
	}
	q = Request{PairRadiusM: 100, Grain: "day", Left: Input{SpaceFields: []string{"x", "y"}, TimeFields: []string{"updated_at"}}}
	runJoin(t, a, b, q, "invalid_request")
	q.Left.CRS = spaceGeographic
	if out := runJoin(t, a, b, q, ""); out.TotalPairs != 1 || out.Left.Space.Valid != 1 {
		t.Fatal(out)
	}
}

func TestPortalJoinHourAndExactKeys(t *testing.T) {
	a := sample(Row{"timestamp": "2025-10-26T02:01:00+02:00", "id": "01"},
		Row{"timestamp": "2025-10-26T02:02:00+01:00", "id": "01"},
		Row{"timestamp": "2025-10-26T02:03:00+01:00", "id": 1},
		Row{"timestamp": "2025-10-26T02:02:00+01:00", "id": ""},
		Row{"timestamp": "2025-10-26T02:03:00+01:00", "id": Row{}})
	b := sample(Row{"date": "2025-10-26T00:00:00Z", "station": "01"}, Row{"date": "2025-10-26T01:00:00Z", "station": "01"})
	q := Request{Grain: "hour", Left: Input{MatchFields: []string{"id"}}, Right: Input{MatchFields: []string{"station"}}}
	out := runJoin(t, a, b, q, "")
	if out.TotalPairs != 2 || *out.MatchedBuckets != 2 || out.Matches[0].Bucket != "2025-10-26T02:00:00+02:00" || out.Matches[1].Bucket != "2025-10-26T02:00:00+01:00" || out.Left.Excluded["missing_key"] != 1 || out.Left.Excluded["invalid_key"] != 1 {
		t.Fatal(out)
	}
	q.Start = "2025-10-26T02:00:00+02:00"
	q.End = "2025-10-26T02:00:00+01:00"
	if out = runJoin(t, a, b, q, ""); out.TotalPairs != 1 || out.Matches[0].RightOffset != 0 {
		t.Fatal(out)
	}
	q.End = "2025-10-26T02:30:00+01:00"
	runJoin(t, a, b, q, "invalid_request")
	q = Request{Grain: "day", Left: Input{SourceTimezone: "UTC", TimeFields: []string{"data_lectura"}}}
	a = sample(Row{"data_lectura": "2025-04-15T23:30:00"})
	b = sample(Row{"data": "2025-04-16"})
	if out = runJoin(t, a, b, q, ""); out.TotalPairs != 1 || out.Matches[0].Bucket != "2025-04-16" {
		t.Fatal(out)
	}
}

func TestPortalJoinRejectRequests(t *testing.T) {
	a := sample(Row{"codi_ine": "08019", "data": nil, "id": "2025"})
	if temporalAxis(a, time.UTC).Status != "no_usable_values" {
		t.Fatal("invented a date")
	}
	runJoin(t, a, a, Request{Grain: "day", SameMunicipality: true}, "unusable_join_key")
	for _, q := range []Request{{}, {Grain: "invalid"}, {Grain: "day", Start: "2025"}, {Grain: "day", Start: "2025-02-01", End: "2025-01-01"},
		{PairRadiusM: 0.1}, {PairRadiusM: 10001}, {Grain: "day", Timezone: "local"}, {SameMunicipality: true, Offset: -1},
		{Grain: "hour", Left: Input{MatchFields: []string{"id"}}}, {SameMunicipality: true, Left: Input{Columns: []string{"secret"}}},
		{SameMunicipality: true, Left: Input{TimeFields: []string{"date"}}}, {SameMunicipality: true, Left: Input{CaptureIDs: []string{"x"}}, Right: Input{CaptureIDs: []string{"x"}}}} {
		runJoin(t, a, a, q, "invalid_request")
	}
	if _, err := digest(strings.Repeat("x", outputLimit)); err == nil {
		t.Fatal("oversized output")
	}
}

func TestPortalProfilePageValidation(t *testing.T) {
	p := portals.Result{Mode: "csv", Request: portals.Request{Columns: []string{"name"}}, Datasets: []portals.Dataset{{ID: "test", Fields: []Field{{Name: "lat"}, {Name: "lon"}, {Name: "name"}}}}, Sources: []portals.Source{{SHA256: "aaa"}}}
	if got := outputFields(p); len(got) != 1 || got[0].Name != "name" {
		t.Fatal(got)
	}
	for _, change := range []func(*portals.Result){
		func(z *portals.Result) { z.Datasets[0].Updated = "new" },
		func(z *portals.Result) { z.Sources[0].SHA256 = "bbb" },
		func(z *portals.Result) { z.Request.Columns = []string{"lon"} },
		func(z *portals.Result) { z.Total = new(int) },
	} {
		var z portals.Result
		b, _ := json.Marshal(p)
		if err := json.Unmarshal(b, &z); err != nil {
			t.Fatal(err)
		}
		z.Request.Offset = 20
		if !compatible(p, z) {
			t.Fatal("same query")
		}
		change(&z)
		if compatible(p, z) {
			t.Fatal("different queries accepted")
		}
	}
	dir := t.TempDir()
	id := strings.Repeat("1", 64)
	if err := os.Mkdir(filepath.Join(dir, "portal-pages"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "portal-pages", id+".json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	ids := []string{id}
	if _, err := Profile(t.Context(), dir, ProfileRequest{CaptureIDs: ids}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	if _, err := Join(t.Context(), dir, Request{Left: Input{CaptureIDs: ids}, Grain: "year"}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Profile(ctx, dir, ProfileRequest{CaptureIDs: ids}); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestPortalProfilePublisherAliases(t *testing.T) {
	t1 := sample(Row{"dia": "2026-06-15T00:00:00.000", "hora": "04:50", "utm_x": "416110", "utm_y": "4589073"})
	for i, f := range t1.fields {
		if f.Name == "dia" {
			t1.fields[i].Type = "calendar_date"
		}
	}
	if a := temporalAxis(t1, time.UTC); a.Status != "explicit_required" || len(a.Candidates) != 1 || a.Candidates[0].Kind != "hour" || a.Candidates[0].Valid != 1 || len(a.Candidates[0].Fields) != 2 {
		t.Fatal(a)
	}
	if a := spatialAxis(t1); a.Status != "explicit_required" || a.Candidates[0].Unresolved != 1 {
		t.Fatal(a)
	}
	for _, fields := range [][]Field{spaceTestFields("x_utm_ed50", "y_utm_ed50"), spaceTestFields("lat_epsg_23031", "lon_epsg_23031")} {
		if cs := spaceCandidates(nil, fields); len(cs) > 0 {
			t.Fatal(cs)
		}
	}
	a := sample(Row{"codi_municipi_5": "08001", "codi_municipi_6": "080018", "curs": "2018/2019"})
	b := sample(Row{"ine": "080018", "ubicaci_utmx": "409996", "ubicaci_utmy": "4597378"})
	if temporalAxis(a, time.UTC).Status != "unavailable" || spatialAxis(b).Status != "explicit_required" {
		t.Fatal("school term or unknown CRS misclassified")
	}
	q := Request{SameMunicipality: true}
	if got := runJoin(t, a, b, q, ""); got.TotalPairs != 1 || got.Left.Municipality.Kind != "ine6" || got.Right.Municipality.Kind != "ine6" {
		t.Fatal(got)
	}
	b.rows[0]["ine"] = "080019"
	if got := runJoin(t, a, b, q, ""); got.TotalPairs != 0 {
		t.Fatal(got)
	}
}

func TestPortalJoinMixedPrecision(t *testing.T) {
	a := sample(Row{"date": "2025-03"}, Row{"date": "2025-03-15T00:00:00"})
	b := sample(Row{"date": "2025-03-01"})
	q := Request{Grain: "day", Left: Input{TimeFields: []string{"date"}}}
	runJoin(t, a, b, q, "insufficient_precision")
}
