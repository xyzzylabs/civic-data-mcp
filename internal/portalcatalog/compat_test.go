package portalcatalog

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func compatEntry(t *testing.T, id string, rows ...portaljoin.Row) Entry {
	t.Helper()
	profile, err := Profile(portals.Result{Portal: "barcelona", Datasets: []portals.Dataset{{ID: id}}, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	return Entry{Portal: "barcelona", DatasetID: id, CaptureID: snapshot.Hash([]byte(id)), Status: "sampled", Profile: &profile}
}

func TestCompatibilityTemplates(t *testing.T) {
	a := compatEntry(t, "a", portaljoin.Row{"date": "2025-01-02", "lat": 41.2, "lon": 2.1, "ine": "08019"})
	b := compatEntry(t, "b", portaljoin.Row{"year": "2025", "lat": 41.3, "lon": 2.0, "ine6": "080193"})
	want := []string{"space_time", "municipality_time", "space", "municipality", "time"}
	if modes := Modes(a, b); !slices.Equal(modes, want) {
		t.Fatal(modes)
	}
	got, ok := Compatible(a, b, "", 0)
	if !ok || got.Mode != "space_time" || !got.NeedsRadius || got.Join != nil || got.Grain != "year" {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		mode, grain string
		radius      float64
		town        bool
	}{
		{"space_time", "year", 1, false},
		{"municipality_time", "year", 0, true},
		{"space", "", 10000, false},
		{"municipality", "", 0, true},
		{"time", "year", 0, false},
	} {
		s, ok := Compatible(a, b, tc.mode, tc.radius)
		q := s.Join
		if !ok || q == nil || q.Grain != tc.grain || q.PairRadiusM != tc.radius || q.SameMunicipality != tc.town || q.SpatialPredicate != "" ||
			!slices.Equal(q.Left.CaptureIDs, []string{a.CaptureID}) || !slices.Equal(q.Right.CaptureIDs, []string{b.CaptureID}) {
			t.Fatalf("%s: %+v", tc.mode, q)
		}
	}
	for _, radius := range []float64{-1, 0.5, 10001, math.NaN(), math.Inf(1)} {
		if _, ok := Compatible(a, b, "space", radius); ok {
			t.Fatalf("invalid radius %v", radius)
		}
	}
	if _, ok := Compatible(a, b, "other", 1); ok {
		t.Fatal("unknown mode")
	}
	if _, ok := Compatible(a, a, "time", 0); ok {
		t.Fatal("self comparison")
	}
	b.CaptureID = a.CaptureID
	if _, ok := Compatible(a, b, "time", 0); ok {
		t.Fatal("duplicate capture")
	}
	b.CaptureID = ""
	if s, ok := Compatible(a, b, "time", 0); !ok || s.Join != nil {
		t.Fatal(s)
	}
	b.Status = "empty"
	if modes := Modes(a, b); len(modes) != 0 {
		t.Fatal(modes)
	}
}

func TestCompatibilityAreaAndGrain(t *testing.T) {
	point := compatEntry(t, "point", portaljoin.Row{"timestamp": "2025-10-10T10:00:00Z", "lat": 41.1, "lon": 2.2})
	area := compatEntry(t, "area", portaljoin.Row{"period": "2025-10", "geom": "SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))"})
	other := compatEntry(t, "other", portaljoin.Row{"date": "2025-10-10", "geom": `{"type":"Polygon","coordinates":[[[2,41],[3,41],[3,42],[2,42],[2,41]]]}`})
	for _, tc := range []struct {
		a, b  Entry
		grain string
	}{
		{point, area, "month"}, {area, point, "month"}, {area, other, "month"}, {point, other, "day"},
	} {
		s, ok := Compatible(tc.a, tc.b, "", 0)
		if !ok || s.Mode != "space_time" || s.NeedsRadius || s.Join == nil || s.Join.SpatialPredicate != "intersects" || s.Join.PairRadiusM != 0 || s.Join.Grain != tc.grain {
			t.Fatal(s)
		}
	}
}

func TestIdescatCompatibilityGrain(t *testing.T) {
	series := func(dimension, code string) *Fields {
		p, err := Profile(portals.Result{Portal: "idescat", Datasets: []portals.Dataset{{ID: "a/11/22/cat"}}, Rows: []portaljoin.Row{{dimension: code, "value": 1.0}}})
		if err != nil {
			t.Fatal(err)
		}
		return &p
	}
	year := series("YEAR", "2025")
	semester := series("SEMESTER", "2025S1")
	quarter := series("QUARTER", "2025Q1")
	month := series("MONTH", "2025M02")
	if commonGrain(month, quarter) != "quarter" || commonGrain(semester, month) != "semester" || commonGrain(quarter, semester) != "semester" || commonGrain(year, quarter) != "year" {
		t.Fatal("incorrect common Idescat precision")
	}
}

func TestCompatibilityDoesNotInferCombinedKeys(t *testing.T) {
	a := compatEntry(t, "a", portaljoin.Row{"year": "2025", "lat": 41.2, "lon": 2.1, "ine": "08019"})
	b := compatEntry(t, "b", portaljoin.Row{"year": "2025"}, portaljoin.Row{"lat": 41.2, "lon": 2.1, "ine": "08019"})
	if modes := Modes(a, b); !slices.Equal(modes, []string{"space", "municipality", "time"}) {
		t.Fatal(modes)
	}
	for _, m := range []string{"space_time", "municipality_time"} {
		if _, ok := Compatible(a, b, m, 10); ok {
			t.Fatal("weaker predicate substituted", m)
		}
	}
	for _, row := range []portaljoin.Row{
		{"updated_at": "2025-01-01T10:00:00Z", "geometry": "POINT (2.12 41.2)", "codi_municipi": "08019"},
		{"year": "2025", "date": "2025-04-04", "lat": 0, "lon": 0},
		{"year": "bad", "ine": "01000"},
	} {
		if modes := Modes(a, compatEntry(t, "b", row)); len(modes) != 0 {
			t.Fatal(modes)
		}
	}
}

func compatSaved(t *testing.T, store, pages, name string) Entry {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(pages, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var id portals.Lookup
	if err := json.Unmarshal(b, &id); err != nil {
		t.Fatal(err)
	}
	p, err := portals.Replay(t.Context(), store, id)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := Profile(p)
	if err != nil {
		t.Fatal(err)
	}
	return Entry{Portal: p.Portal, DatasetID: p.Request.DatasetID, CaptureID: id.ID, Status: "sampled", Profile: &profile}
}

// Use the same offline projections as TestPortalJoinReal. A valid template
// can yield zero pairs because the samples need not intersect.
func TestCompatibilityReal(t *testing.T) {
	dir := os.Getenv("CIVIC_JOIN_PORTAL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_JOIN_PORTAL_AUDIT to the directory containing pages and store")
	}
	store := filepath.Join(dir, "store")
	read := func(name string) Entry { return compatSaved(t, store, filepath.Join(dir, "pages"), name) }
	trees, air, town, annual := read("barcelona-dated"), read("generalitat-dated"), read("diba"), read("idescat")
	for _, tc := range []struct {
		a, b   Entry
		mode   string
		radius float64
		want   int
	}{
		{trees, air, "time", 0, 160},
		{trees, air, "space_time", 2000, 0},
		{trees, air, "space_time", 2500, 28},
		{town, annual, "municipality", 0, 3},
		{read("generalitat"), annual, "municipality_time", 0, 45},
		{read("reus"), read("girona"), "space", 5000, 0},
	} {
		s, ok := Compatible(tc.a, tc.b, tc.mode, tc.radius)
		if !ok || s.Join == nil {
			t.Fatalf("%s: %+v", tc.mode, s)
		}
		result, err := portaljoin.Join(t.Context(), store, *s.Join)
		if err != nil || result.TotalPairs != tc.want {
			t.Fatalf("%s: got %d pairs, want %d, error %v", tc.mode, result.TotalPairs, tc.want, err)
		}
	}
}

func TestCompatibilityRealPolygon(t *testing.T) {
	dir := os.Getenv("CIVIC_BULK_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_BULK_AUDIT to the Catalonia polygon and bulk join audit")
	}
	store, pages := filepath.Join(dir, "store"), filepath.Join(dir, "live", "pages")
	a, b := compatSaved(t, store, pages, "seat"), compatSaved(t, store, pages, "girona")
	s, ok := Compatible(a, b, "space", 0)
	if !ok || s.Join == nil || s.Join.SpatialPredicate != "intersects" {
		t.Fatal(s)
	}
	result, err := portaljoin.Join(t.Context(), store, *s.Join)
	if err != nil || result.TotalPairs != 1 {
		t.Fatalf("Girona seat inside municipality: got %d pairs, error %v", result.TotalPairs, err)
	}
}
