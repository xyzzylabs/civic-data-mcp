package layers

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestMunicipalAirMissingAndZero(t *testing.T) {
	var c Cell
	row := make([]string, 34)
	read := func(key string) {
		values, err := airValues(row)
		if err != nil {
			t.Fatal(err)
		}
		addAir(&c, key, values)
	}
	read("A NO2")
	if c.Records != 0 || c.Metrics["empty_slots"] != 24 || c.Metrics["rows_without_values"] != 1 || c.Ranges != nil {
		t.Fatal(c)
	}
	row[10], row[33] = "0", "2.5"
	read("A NO2")
	row[10], row[33] = "0.1", ""
	read("A CO")
	if c.Records != 2 || c.Metrics["numeric_slots"] != 3 || c.Metrics["empty_slots"] != 69 || c.Ranges["A NO2"] != (Extent{0, 2.5}) || c.Ranges["A CO"] != (Extent{0.1, 0.1}) {
		t.Fatal(c)
	}
	for _, bad := range []string{"NaN", "Inf", "1,5", "?"} {
		row[10] = bad
		if _, err := airValues(row); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := airValues(row[:9]); err == nil {
		t.Fatal("missing columns")
	}
}

func TestMunicipalPairOverlap(t *testing.T) {
	// Only the station at a matched point can contribute its dates.
	// A shared day with two nearby sites counts once in the union.
	dir := []site{{key: "AA", lat: 41, lon: 2}}
	air := []site{
		{key: "B", lat: 41, lon: 2, present: []bool{true, true, false, true}},
		{key: "A", lat: 41, lon: 2, present: []bool{true, false, false, false}},
		{key: "C", lat: 42, lon: 2, present: []bool{false, false, true, false}},
	}
	for _, reverse := range []bool{false, true} {
		r := run{q: Request{PairRadius: 1}, refs: map[string]int{"xema": 1}, sources: []source{{kind: "air"}, {kind: "xema"}, {kind: "xema-stations"}}}
		r.data.sites = [][]site{air, nil, dir}
		if reverse {
			r.sources[0], r.sources[2] = r.sources[2], r.sources[0]
			slices.Reverse(r.data.sites)
		}
		rows := make([]Row, 4)
		for i, n := range []int{1, 1, 1, 0} {
			rows[i].Cells = []*Cell{nil, {Records: n}, nil}
		}
		r.pairSites(rows)
		g := r.out.Pairs[0]
		if len(r.out.Pairs) != 1 || g.Matches != 2 || *g.Joint != 2 || *g.Examples[0].Joint != 1 || *g.Examples[1].Joint != 2 || len(rows[0].PairedAirIDs) != 2 || len(rows[2].PairedAirIDs) != 0 || len(rows[3].PairedAirIDs) != 0 {
			t.Fatal(g, rows)
		}
	}
}

func TestMunicipalDistanceAndLimits(t *testing.T) {
	a := Area{Lat: 42.2, Lon: 1.02}
	delta := a.project(xy{1.02, 42.201})
	edge := math.Hypot(delta.x, delta.y)
	r := run{q: Request{PairRadius: edge}, sources: []source{{kind: "schools"}, {kind: "air"}}}
	r.data.sites = [][]site{nil, {{key: "E", lat: a.Lat, lon: a.Lon}}}
	for i := 24; i >= 0; i-- {
		r.data.sites[0] = append(r.data.sites[0], site{key: fmt.Sprintf("%02d", i), lat: 42.201, lon: 1.02})
	}
	r.pairSites(nil)
	g := r.out.Pairs[0]
	if g.Matches != 25 || g.LeftMatched != 25 || g.RightMatched != 1 || g.Joint != nil || len(g.Examples) != 20 || g.Examples[0].Left != "00" || g.Examples[19].Left != "19" {
		t.Fatal(g)
	}
	r.q.PairRadius = math.Nextafter(edge, 0)
	r.pairSites(nil)
	if r.out.Pairs[1].Matches != 0 {
		t.Fatal("rounded a distance into range")
	}
	r.area = Area{Lat: a.Lat, Lon: a.Lon, Radius: edge}
	if _, state := r.location("school", "42.201", "1.02"); state != inside {
		t.Fatal("excluded inclusive boundary")
	}
	for _, invalid := range []string{"", "NaN", "0", "41x"} {
		if _, state := r.location("school", invalid, "1"); state != noPoint {
			t.Fatal(invalid)
		}
	}
}

func TestMunicipalSelectionBounds(t *testing.T) {
	q := Request{IDs: []string{strings.Repeat("a", 64)}, Grain: "snapshot", PairRadius: 1000}
	for _, v := range []float64{-1, 0, 0.5, 10000.01, math.NaN()} {
		bad := q
		bad.PairRadius = v
		if ValidatePlan(bad) == nil {
			t.Fatal("accepted radius", v)
		}
	}
	r := testWindow(t, q)
	r.sources = []source{{kind: "schools"}}
	if r.validateMunicipal() == nil {
		t.Fatal("a single layer cannot be paired")
	}
	for _, tc := range []struct{ day, want string }{{"2025-08-31", "2024"}, {"2025-09-01", "2025"}} {
		d, _ := time.ParseInLocation(time.DateOnly, tc.day, r.loc)
		if SchoolEdition(d) != tc.want {
			t.Fatal(tc.day)
		}
	}
	m := snapshot.Manifest{DatasetID: "pack:example:air", Profile: &snapshot.Profile{City: "example"}}
	if Supported(m) {
		t.Fatal("a dataset label alone must not grant an observation capability")
	}
}
