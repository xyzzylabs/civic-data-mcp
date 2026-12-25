package layers

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const sampleRings = `[[[2.1,41.3],[2.2,41.3],[2.2,41.4],[2.1,41.4],[2.1,41.3]],[[2.14,41.34],[2.14,41.36],[2.16,41.36],[2.16,41.34],[2.14,41.34]]]`
const sampleDistrict = `{"type":"Polygon","coordinates":` + sampleRings + `}`
const sampleIslands = `{"type":"MultiPolygon","coordinates":[` + sampleRings + `,[[[2.3,41.3],[2.4,41.3],[2.4,41.4],[2.3,41.3]]]]}`

func TestAreaPolygons(t *testing.T) {
	a := Area{District: "01"}
	if !a.Active() || a.Contains(41.32, 2.12) {
		t.Fatal("unloaded district selected a point")
	}
	if err := a.SetDistrict(sampleIslands); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		lat, lon float64
		ok       bool
	}{
		{41.32, 2.12, true}, {41.35, 2.15, false}, {41.35, 2.16, true}, {41.35, 2.1, true},
		{41.36, 2.14, true}, {41.4, 2.2, true}, {41.4, 2.21, false}, {41.32, 2.37, true},
		{41.35, 2.35, true}, {41.39, 2.31, false}, {41.4, 2.39, false}, {41.35, 2.25, false},
	} {
		if a.Contains(tc.lat, tc.lon) != tc.ok {
			t.Fatal(tc)
		}
	}
	for path, want := range map[string]bool{
		"2.01,41.35,2.24,41.35":          true,  // endpoints outside
		"2.1,41.2,2.1,41.45":             true,  // collinear edge
		"2.01,41.21,2.1,41.3":            true,  // touches a vertex
		"2.15,41.35,2.145,41.345":        false, // entirely inside a hole
		"2.15,41.35,2.14,41.35":          true,
		"2.21,41.4,2.29,41.4":            false,
		"2.22,41.32,2.41,41.32":          true,
		"2.22,41.32,2.22,41.32":          false,
		"2.11,41.32,2.11,41.32":          true,
		"2.05,41.32,2.05,41.5,2.21,41.5": false,
	} {
		if ok, err := a.Road(path); err != nil || ok != want {
			t.Fatal(path, ok, err)
		}
	}
	if _, err := a.Intersects(sampleDistrict); err == nil {
		t.Fatal("district selector requires exact code match")
	}
}

func TestAreaCircle(t *testing.T) {
	a := Area{Lat: 41.35, Lon: 2.15, Radius: 500}
	if !a.Active() || !a.Contains(41.35, 2.15) || a.Contains(41.35, 2.16) {
		t.Fatal("circle")
	}
	for path, want := range map[string]bool{
		"2.12,41.35,2.17,41.35":            true,
		"2.12,41.39,2.14,41.35,2.17,41.35": true,
		"2.12,41.39,2.15,41.39,2.18,41.39": false,
		"2.14,41.35,2.14,41.35":            false,
		"2.15,41.35,2.15,41.35":            true,
		"2.14,41.35,2.144,41.35":           false,
	} {
		if ok, err := a.Road(path); err != nil || ok != want {
			t.Fatal(path, ok, err)
		}
	}
	a.Radius = 6371000 * math.Pi / 180 * 0.01
	if ok, err := a.Road("2.12,41.36,2.17,41.36"); err != nil || !ok {
		t.Fatal("missing tangent", ok, err)
	}
	if err := a.SetDistrict(sampleDistrict); err == nil {
		t.Fatal("accepted conflicting selectors")
	}
	for _, tc := range []struct {
		lat, lon, radius float64
		want             bool
	}{
		{41.35, 2.15, 500, false}, // circle in a hole
		{41.35, 2.15, 900, true},  // crossing the hole boundary
		{41.35, 2.11, 1, true},    // wholly within district
		{41.35, 2.099, 100, true}, // small circle intersecting a long edge
		{41.35, 2.099, 70, false},
		{41.32, 2.365, 1, true}, // island
		{41.35, 2.15, 10000, true},
	} {
		a := Area{Lat: tc.lat, Lon: tc.lon, Radius: tc.radius}
		if ok, err := a.Intersects(sampleIslands); err != nil || ok != tc.want {
			t.Fatal(tc, ok, err)
		}
	}
}

func TestAreaValidation(t *testing.T) {
	var a Area
	if a.Active() || !a.Contains(41.3, 2.1) || a.Contains(math.NaN(), 2.1) || a.Contains(41.3, math.Inf(1)) {
		t.Fatal("invalid default area")
	}
	if ok, err := a.Intersects(sampleDistrict); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := a.Road("2.1,41.3,2.2,41.4"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for _, bad := range []string{"", "2.1,41.3", "41.3,2.1,41.3,2.2", "2.1,41.3,2.2", "2.1,41.3,2.2,41.4,bad,41.4", "2.1,41.3,2.2,NaN", "2.1,41.3,0x1p1,41.3", "2.1,41.3,2.2,1_00"} {
		if ok, err := a.Road(bad); err == nil || ok {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{
		`{`, `{"type":"Point"}`, `{"type":"MultiPolygon","coordinates":[]}`,
		`{"type":"Polygon","coordinates":null}`, `{"type":"Polygon","coordinates":[[]]}`,
		`{"type":"Polygon","coordinates":[[[2.1,41.2],[2.2,41.2],[2.3,41.2],[2.1,41.2]]]}`,
		strings.Replace(sampleDistrict, "2.1,41.3", "2.1,41.35", 1),
		strings.Replace(sampleDistrict, "2.1,41.3", "2.1,41.3,1", 1),
		strings.Replace(sampleDistrict, "2.1,41.3", "2.1,null", 1),
	} {
		if err := a.SetDistrict(bad); err == nil {
			t.Fatal(bad)
		}
		if ok, err := a.Intersects(bad); ok || err == nil {
			t.Fatal(bad)
		}
	}
}

// Optional private check on both road-map references and all supplied polygons.
// The two road-map pins share a body, so count each physical section once.
func TestAreaReference(t *testing.T) {
	path := os.Getenv("CIVIC_INVENTORY")
	if path == "" {
		t.Skip("set CIVIC_INVENTORY and CIVIC_STORE for the district and road check")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries []snapshot.Snapshot
	if err = json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	roads := map[string]string{}
	areas := map[string]string{}
	for _, s := range entries {
		kind := s.Source.Parser
		if kind != "native-road-map/v1" && kind != "native-districts/v1" {
			continue
		}
		m, index, raw, err := snapshot.LoadSource(os.Getenv("CIVIC_STORE"), s.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tabular.Visit(m, index, raw, func(row []string) error {
			if kind == "native-road-map/v1" {
				if old, ok := roads[row[0]]; ok && old != row[2] {
					t.Fatal("ambiguous road", row[0])
				}
				roads[row[0]] = row[2]
			} else {
				areas[row[0]] = row[4]
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(roads) != 527 || len(areas) != 10 {
		t.Fatal("unexpected reference collection", len(roads), len(areas))
	}
	circle := Area{Lat: 41.387, Lon: 2.17, Radius: 500}
	hits := func(a *Area) int {
		n := 0
		for id, path := range roads {
			ok, err := a.Road(path)
			if err != nil {
				t.Fatal(id, err)
			}
			if ok {
				n++
			}
		}
		return n
	}
	// Independent checks on the 2026-12-18 WKT and CSV used winding
	// angles, parametric line intersections and a quadratic circle test.
	if n := hits(&circle); n != 21 {
		t.Fatalf("500 m circle hit %d roads", n)
	}
	small := circle
	small.Radius = 100
	// Section 177 crosses the 100 m circle without a vertex in the circle.
	if ok, err := small.Road(roads["177"]); err != nil || !ok || hits(&small) != 1 {
		t.Fatal("missing segment crossing", ok, err)
	}
	want := map[string]int{"01": 44, "02": 147, "03": 44, "04": 60, "05": 77, "06": 53, "07": 47, "08": 38, "09": 53, "10": 103}
	for id, n := range want {
		area := Area{District: id}
		if err := area.SetDistrict(areas[id]); err != nil {
			t.Fatal(id, err)
		}
		if area.Contains(circle.Lat, circle.Lon) != (id == "02") {
			t.Fatalf("unexpected point result for %s", id)
		}
		ok, err := circle.Intersects(areas[id])
		if err != nil || ok != (id == "01" || id == "02") {
			t.Fatal(id, ok, err)
		}
		if got := hits(&area); got != n {
			t.Fatalf("district %s hit %d roads, expected %d", id, got, n)
		}
	}
}
