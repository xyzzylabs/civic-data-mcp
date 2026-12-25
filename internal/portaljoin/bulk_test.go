package portaljoin

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func installCSV(t *testing.T, root, ds, body string, cols ...string) TableInfo {
	t.Helper()
	f := filepath.Join(t.TempDir(), "table.csv")
	if err := os.WriteFile(f, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	pin := TablePin{DatasetID: ds, Format: "csv", URL: "https://example.org/" + ds, AccessDate: "2025-01-02", SHA256: snapshot.Hash([]byte(body)), Columns: cols}
	b, _ := json.Marshal(pin)
	info, err := ImportTable(root, f, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return info
}
func TestBulkPartitionsAndIntegrity(t *testing.T) {
	root := t.TempDir()
	const body = "id;year;private\n01;2025;a\n02;2024;b"
	a := installCSV(t, root, "sample", body, "id", "year")
	b := installCSV(t, root, "sample", "id;year;private\n03;2023;c", "id", "year")
	if a.ID != installCSV(t, root, "sample", body, "id", "year").ID {
		t.Fatal("unstable import ID")
	}
	ids := []string{a.ID, b.ID}
	p, err := Profile(t.Context(), root, ProfileRequest{TableIDs: ids})
	if err != nil || len(p.Scope.Tables) != 2 || p.Scope.Rows != 3 || len(p.Fields) != 2 || p.Time.Selected.Valid != 3 {
		t.Fatal(p, err)
	}
	q := Request{Left: Input{TableIDs: ids, Columns: []string{"id"}}, Right: Input{TableID: installCSV(t, root, "years", "year;value\n2023;2").ID}, Grain: "year"}
	got, err := Join(t.Context(), root, q)
	if err != nil || got.TotalPairs != 1 || got.Matches[0].LeftOffset != 2 || got.Matches[0].LeftValues["id"] != "03" {
		t.Fatal(got, err)
	}
	q.Left.Columns = []string{"private"}
	if _, err := Join(t.Context(), root, q); err == nil {
		t.Fatal("exposed unselected field")
	}
	c := installCSV(t, root, "other", body)
	for _, args := range []ProfileRequest{{TableID: "../escape"}, {TableIDs: []string{a.ID, a.ID}}, {TableIDs: []string{a.ID, c.ID}}, {TableIDs: ids, TableID: a.ID}, {TableID: a.ID, CaptureIDs: []string{a.ID}}} {
		if _, err := Profile(t.Context(), root, args); err == nil {
			t.Fatal("unexpected success", args)
		}
	}
	for _, item := range []struct{ id, name string }{{a.ID, "source"}, {b.ID, "pin.json"}} {
		f := filepath.Join(root, tableDir, item.id, item.name)
		if err := os.Chmod(f, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("corrupt"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Profile(t.Context(), root, ProfileRequest{TableID: item.id}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
			t.Fatal(err)
		}
	}
}
func TestBulkInvalidPinAndIncompleteExport(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "left", "id,year\n1,2025\n2,2025")
	b := installCSV(t, root, "right", "id,year\n1,2025\n2,2024")
	pin := a.Pin
	pin.SHA256 = b.Pin.SHA256
	src := filepath.Join(root, tableDir, a.ID, "source")
	raw, _ := json.Marshal(pin)
	if _, err := ImportTable(root, src, bytes.NewReader(raw)); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	for _, bad := range []string{"{}", `{"url":"https://example.org","url":"other"}`, strings.Repeat("x", pinLimit+1)} {
		if _, err := ImportTable(root, src, strings.NewReader(bad)); err == nil {
			t.Fatal("invalid pin accepted")
		}
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "all.ndjson")
	q := Request{Left: Input{TableID: a.ID}, Right: Input{TableID: b.ID}, Grain: "year", Limit: 1}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Export(ctx, root, f, q); err != context.Canceled {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatal("partial output")
	}
	got, err := Export(t.Context(), root, f, q)
	if err != nil || got.Rows != 2 || len(got.Result.Matches) != 1 {
		t.Fatal(err, got)
	}
	if _, err := Export(t.Context(), root, f, q); err == nil {
		t.Fatal("overwrote prior export")
	}
	if data, err := os.ReadFile(f); err != nil || snapshot.Hash(data) != got.SHA256 {
		t.Fatal("output changed")
	}
}

func TestBulkIndexAndWindow(t *testing.T) {
	rows := make([]Row, 4000)
	for i := range rows {
		rows[i] = Row{"id": "a", "year": 2024}
	}
	a := sample(rows...)
	b := sample(rows...)
	q := Request{Grain: "year", Offset: 15999998, Limit: 3}
	out := runJoin(t, a, b, q, "")
	if out.TotalPairs != 16000000 || len(out.Matches) != 2 || out.NextOffset != nil || out.Matches[0].RightOffset != 3998 || out.Left.MatchedRows != 4000 || out.Right.MatchedRows != 4000 {
		t.Fatal(out)
	}
	q.UniquePairs = true
	q.Offset = 0
	out = runJoin(t, a, a, q, "")
	if out.TotalPairs != 7998000 || out.Matches[0].RightOffset != 1 || out.Left.MatchedRows != 3999 || out.Right.MatchedRows != 3999 {
		t.Fatal(out)
	}
}

func TestBulkIndexMatchesScan(t *testing.T) {
	var rows []Row
	for i := 0; i < 120; i++ {
		rows = append(rows, Row{"lon": 2.0 + float64((i*37)%120)/1000, "lat": 41.9 + float64(i%13)/1000, "id": i % 3})
	}
	a, b := sample(rows...), sample(slices.Clone(rows)...)
	slices.Reverse(b.rows)
	q := Request{PairRadiusM: 1800, Limit: 17, Offset: 18}
	q.Left.MatchFields = []string{"id"}
	q.Right.MatchFields = q.Left.MatchFields
	var want [][2]int
	for i, x := range a.rows {
		for j, y := range b.rows {
			if x["id"] == y["id"] && distance(Point{x["lat"].(float64), x["lon"].(float64)}, Point{y["lat"].(float64), y["lon"].(float64)}) <= q.PairRadiusM {
				want = append(want, [2]int{i, j})
			}
		}
	}
	out := runJoin(t, a, b, q, "")
	var got [][2]int
	for _, m := range out.Matches {
		got = append(got, [2]int{m.LeftOffset, m.RightOffset})
	}
	if out.TotalPairs != len(want) || !reflect.DeepEqual(got, want[18:35]) {
		t.Fatal(len(want), out)
	}
}

func TestBulkGeometryAndPredicateChecks(t *testing.T) {
	a := sample(Row{"geometry": "SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))", "year": 2025})
	b := sample(Row{"lat": 41.2, "lon": 2.01, "year": 2025}, Row{"lat": 41.2, "lon": 2, "year": 2025}, Row{"lat": 41.5, "lon": 2.11, "year": 2024})
	for _, q := range []Request{{SpatialPredicate: "near"}, {IncludeIntersection: true, Grain: "year"}, {SpatialPredicate: "touches", PairRadiusM: 2}, {SpatialPredicate: "within", UniquePairs: true}, {PairRadiusM: 10}, {SpatialPredicate: "overlaps"}} {
		runJoin(t, a, b, q, "invalid_request")
	}
	runJoin(t, b, b, Request{SpatialPredicate: "intersects"}, "invalid_request")
	q := Request{SpatialPredicate: "contains", Grain: "year", IncludeIntersection: true}
	if got := runJoin(t, a, b, q, ""); got.TotalPairs != 1 || got.Matches[0].Intersection["type"] != "Point" {
		t.Fatal(got)
	}
	q.SpatialPredicate = "covers"
	if got := runJoin(t, a, b, q, ""); got.TotalPairs != 2 {
		t.Fatal(got)
	}
	q.SpatialPredicate = "boundary_intersects"
	if got := runJoin(t, a, b, q, ""); got.TotalPairs != 1 || got.Matches[0].RightOffset != 1 {
		t.Fatal(got)
	}
	mixed := sample(Row{"geometry": Row{"type": "Point", "coordinates": []any{2, 41}}}, Row{"geometry": Row{"type": "Polygon", "coordinates": []any{[]any{[]any{2, 41}, []any{3, 41}, []any{3, 42}, []any{2, 41}}}}})
	q = Request{SpatialPredicate: "intersects", Left: Input{SpaceFields: []string{"geometry"}}}
	runJoin(t, mixed, a, q, "invalid_request")
}

func TestBulkExportLargePreview(t *testing.T) {
	root := t.TempDir()
	a := installCSV(t, root, "left", "id,year\n"+strings.Repeat("x", 600*1024)+",2025")
	b := installCSV(t, root, "right", "id,year\n1,2025")
	q := Request{Left: Input{TableID: a.ID, Columns: []string{"id"}}, Right: Input{TableID: b.ID}, Grain: "year"}
	if _, err := Join(t.Context(), root, q); err == nil {
		t.Fatal("oversized page should fail")
	}
	dest := filepath.Join(t.TempDir(), "pairs.ndjson")
	got, err := Export(t.Context(), root, dest, q)
	if err != nil || got.Rows != 1 || got.Bytes < 600*1024 || len(got.Result.Matches) != 0 || got.Result.NextOffset != nil || !strings.Contains(got.Result.Note, "preview omitted") {
		t.Fatal(got, err)
	}
}

func TestBulkMunicipalityIndex(t *testing.T) {
	rows := make([]Row, 5000)
	for i := range rows {
		rows[i] = Row{"codi_municipi": "080193"}
	}
	a := sample(rows...)
	in := Input{MunicipalityField: "codi_municipi"}
	q := Request{Left: in, Right: in, SameMunicipality: true}
	if got := runJoin(t, a, a, q, ""); got.TotalPairs != 25000000 {
		t.Fatal(got)
	}
	b := sample(Row{"codi_municipi": "08019"}, Row{"codi_municipi": "080191"})
	if got := runJoin(t, a, b, q, ""); got.TotalPairs != 5000 || got.Right.MatchedRows != 1 {
		t.Fatal(got)
	}
}
