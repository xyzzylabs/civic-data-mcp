package research

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestGridProjection(t *testing.T) {
	// UTM zone 31N has a central meridian of 3 degrees East. Independent
	// Snyder meridional-arc values (GRS80, terms through the sixth power)
	// at Barcelona sites are compared to the Krüger implementation.
	for _, q := range []struct{ lat, lon, east, north float64 }{
		{0, 3, 500000, 0},
		{41.4, 3, 500000, 4583162.40327},
		{41.38563194, 2.168720219, 430496.84851, 4581900.65138},
		{41.41864, 2.12379, 426777.26933, 4585602.18059},
	} {
		x, y := project(q.lat, q.lon)
		if !(math.Hypot(x-q.east, y-q.north) < 0.01) {
			t.Fatalf("projection of %v: got %.5f,%.5f", q, x, y)
		}
	}
}
func TestGridRadiusInclusive(t *testing.T) {
	if step != 250 || radius != 500 {
		t.Fatal("unexpected research grid specification")
	}
	g := grid{Index: map[cell]int{}}
	for x := 1697; x <= 1703; x++ {
		for y := 18327; y <= 18333; y++ {
			g.Index[cell{x, y}] = len(g.Index)
		}
	}
	const east, north = 425125.0, 4582625.0
	got := g.nearby(east, north)
	// Lattice points with dx²+dy² <= 4. Four of these are exactly 500 m.
	if len(got) != 13 {
		t.Fatalf("expected 13 nearby sites at a cell centre, got %d", len(got))
	}
	seen := map[int]bool{}
	edge := 0
	for _, l := range got {
		if seen[l.index] || l.distance > 500 {
			t.Fatal(l)
		}
		if l.distance == 500 {
			edge++
		}
		seen[l.index] = true
	}
	if edge != 4 {
		t.Fatalf("lost radius boundary: %v", got)
	}
	single := grid{Index: map[cell]int{{1700, 18330}: 0}}
	if len(single.nearby(east+300, north+400)) != 1 || len(single.nearby(east+300.01, north+400)) != 0 {
		t.Fatal("diagonal radius check failed")
	}
}
func TestGridBoundaries(t *testing.T) {
	type district struct {
		Code string `json:"Codi_Districte"`
		WKT  string `json:"geometria_etrs89"`
	}
	regions := []district{
		{"01", "POLYGON ((420010 4580010,420740 4580010,420740 4580740,420010 4580740,420010 4580010),(420249 4580249,420249 4580501,420501 4580501,420501 4580249,420249 4580249))"},
	}
	for i := 2; i <= 10; i++ {
		x := 420000 + i*1000
		// The right edge lies exactly on a grid line. A closed intersection
		// includes that neighbouring cell too.
		regions = append(regions, district{fmt.Sprintf("%02d", i), fmt.Sprintf("POLYGON ((%d 4580010,%d 4580010,%d 4580020,%d 4580020,%d 4580010))", x+10, x+250, x+250, x+10, x+10)})
	}
	build := func(ds []district, key byte) (grid, error) {
		data, err := json.Marshal(ds)
		if err != nil {
			t.Fatal(err)
		}
		return makeGrid(data, bytes.Repeat([]byte{key}, 32))
	}
	g, err := build(regions, 1)
	if err != nil || len(g.Cells) != 8+2*9 {
		t.Fatal(err, len(g.Cells))
	}
	if _, ok := g.Index[cell{1681, 18321}]; ok {
		t.Fatal("cell entirely inside a hole")
	}
	slices.Reverse(regions)
	g2, err := build(regions, 1)
	if err != nil || !slices.Equal(g.Cells, g2.Cells) || !slices.Equal(g.IDs, g2.IDs) {
		t.Fatal("district order changed the panel", err)
	}
	g3, err := build(regions, 2)
	if err != nil || !slices.Equal(g.Cells, g3.Cells) || slices.Equal(g.IDs, g3.IDs) {
		t.Fatal("key separation", err)
	}
	if _, err := build(regions[:9], 1); err == nil {
		t.Fatal("missing district accepted")
	}
	code := regions[0].Code
	for _, bad := range []district{regions[1], {"00", regions[0].WKT}, {code, "POINT (430000 4580000)"}, {code, "POLYGON EMPTY"}, {code, "POLYGON ((2 41,2 42,3 42,2 41))"}, {code, "POLYGON ((430000 4580000,430200 4580200,430200 4580000,430000 4580200,430000 4580000))"}} {
		regions[0] = bad
		if _, err := build(regions, 1); err == nil {
			t.Fatalf("accepted district %+v", bad)
		}
	}
}

func TestResearchGridReference(t *testing.T) {
	dir := os.Getenv("CIVIC_RESEARCH_RAW")
	if dir == "" {
		t.Skip("set CIVIC_RESEARCH_RAW to the reference district file directory")
	}
	data, err := os.ReadFile(filepath.Join(dir, boundaryFile))
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Hash(data) != "af77999dcfcc336a22ff51c25bb3d4e76c6435eeffee4280307469d347682e12" {
		t.Fatal("unexpected district edition")
	}
	g, err := makeGrid(data, bytes.Repeat([]byte{17}, 32))
	if err != nil {
		t.Fatal(err)
	}
	// Independent Python check: scanline parity identified 1,628 cell
	// centres in the district union. Liang-Barsky clipping found another
	// 247 cells touching a district edge. Compare all sorted XY pairs.
	if len(g.Cells) != 1875 || len(g.IDs) != 1875 || len(g.Index) != 1875 {
		t.Fatal(len(g.Cells), len(g.IDs), len(g.Index))
	}
	var pairs bytes.Buffer
	seen := map[string]bool{}
	for i, c := range g.Cells {
		if g.Index[c] != i || seen[g.IDs[i]] || len(g.IDs[i]) != 24 {
			t.Fatalf("invalid cell %v", c)
		}
		pairs.WriteString(strconv.Itoa(c.X) + "," + strconv.Itoa(c.Y) + "\n")
		seen[g.IDs[i]] = true
	}
	if snapshot.Hash(pairs.Bytes()) != "c4583d97a5f6ca857f795d238a892e709ef91ed2fb9af81c6f726aab6415b75b" {
		t.Fatal("district grid differs from independent rasterization")
	}
	x, y := project(41.38563194, 2.168720219)
	if links := g.nearby(x, y); len(links) != 14 {
		t.Fatal(links)
	}
}
