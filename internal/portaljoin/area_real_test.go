package portaljoin

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// The GeoJSON fixtures are independent conversions of the published WGS84
// WKT arrays. Both representations must preserve all rings and coordinates.
func TestAreaRealBarcelona(t *testing.T) {
	dir := os.Getenv("CIVIC_AREA_FIXTURES")
	if dir == "" {
		t.Skip("set CIVIC_AREA_FIXTURES to the Barcelona boundary fixture directory")
	}
	read := func(name string, v any) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatal(err)
		}
	}
	load := func(layer string, n int) []*area {
		var wkts []Row
		var fc struct{ Features []Row }
		read("raw/"+layer+".json", &wkts)
		read("raw/"+layer+".geojson", &fc)
		if len(wkts) != n || len(fc.Features) != n {
			t.Fatalf("%s: expected %d rows", layer, n)
		}
		cs := areaCandidates(wkts, []Field{{Name: "geometria_wgs84"}})
		gs := areaCandidates(fc.Features, []Field{{Name: "geometry"}})
		if len(cs) != 1 || len(gs) != 1 || cs[0].CRS != spaceGeographic || cs[0].ExplicitOnly || gs[0].ExplicitOnly {
			t.Fatal(cs, gs)
		}
		polygons := make([]*area, n)
		for i, r := range wkts {
			a, sa := parseArea(r, cs[0])
			b, sb := parseArea(fc.Features[i], gs[0])
			if sa != "" || sb != "" || a.shape.AsText() != b.shape.AsText() {
				t.Fatalf("%s %d: WKT %s, GeoJSON %s", layer, i, sa, sb)
			}
			polygons[i] = a
		}
		return polygons
	}
	districts := load("districts", 10)
	neighbourhoods := load("neighbourhoods", 73)
	counts := map[string]int{}
	var ref struct {
		NeighbourhoodDistrict struct{ Intersects, BoundariesMeet, TouchOnly, Within, Overlaps int }
	}
	read("reference.json", &ref)
	nd := ref.NeighbourhoodDistrict
	want := map[string]int{"intersects": nd.Intersects, "boundary_intersects": nd.BoundariesMeet, "touches": nd.TouchOnly, "contains": nd.Within, "covers": nd.Within, "overlaps": nd.Overlaps}
	for i, d := range districts {
		for j, n := range neighbourhoods {
			if !d.shape.Envelope().Intersects(n.shape.Envelope()) {
				continue
			}
			for _, predicate := range []string{"intersects", "contains", "covers", "touches", "overlaps", "boundary_intersects"} {
				ok, err := relateAreas(d, Point{}, n, Point{}, predicate)
				if err != nil {
					t.Fatal(err)
				}
				if ok {
					counts[predicate]++
					var overlay func(*area, *area) (json.RawMessage, error)
					switch predicate {
					case "intersects":
						overlay = areaIntersection
					case "boundary_intersects":
						overlay = areaBoundaryIntersection
					default:
						continue
					}
					m1, e1 := overlay(d, n)
					m2, e2 := overlay(d, n)
					if e1 != nil || e2 != nil || !json.Valid(m1) || !bytes.Equal(m1, m2) {
						t.Errorf("nondeterministic or failed %s overlay on rows %d and %d (%v, %v)", predicate, i, j, e1, e2)
					}

				}
			}
		}
	}
	if !maps.Equal(counts, want) {
		t.Fatalf("Barcelona district and neighbourhood pairs %v, want %v", counts, want)
	}
	t.Log("Barcelona district and neighbourhood pairs", counts)
}
