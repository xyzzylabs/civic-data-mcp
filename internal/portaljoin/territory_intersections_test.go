package portaljoin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestTerritoryIntersectionsCatalonia(t *testing.T) {
	root := os.Getenv("CIVIC_EXPANDED")
	if root == "" {
		t.Skip("set CIVIC_EXPANDED to replay the education areas sample")
	}
	raw, err := os.ReadFile(filepath.Join(root, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Coverage   []Coverage `json:"coverage"`
		Boundaries []string   `json:"territory_table_ids"`
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	var id string
	for _, c := range report.Coverage {
		if c.Scope.Portal == "generalitat" && c.Scope.DatasetID == "ne55-4fc5" {
			id = c.Scope.SampleID
		}
	}
	if id == "" {
		t.Skip("report does not include ne55-4fc5")
	}
	store := filepath.Join(root, "store")
	boundaries, err := LoadTerritories(t.Context(), store, report.Boundaries)
	if err != nil {
		t.Fatal(err)
	}
	budget := byteLimit
	input := Input{SampleID: id}
	data, err := loadSide(t.Context(), store, input, &budget)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	n := 0
	for i, row := range data.rows {
		a, why := parseArea(row, Candidate{Kind: "polygon", Fields: []string{"the_geom"}, CRS: spaceGeographic})
		if why != "" {
			t.Fatal(i, why)
		}
		k := &keyed{area: a}
		code, reason, err := boundaries.locate(t.Context(), k)
		if err != nil || code != "" || reason != "boundary_or_crossing" {
			t.Fatal(i, code, reason, err)
		}
		codes, err := boundaries.Intersections(t.Context(), k)
		if err != nil || len(codes) < 2 || !slices.IsSorted(codes) {
			t.Fatal(i, codes, err)
		}
		for j, code := range codes {
			if _, ok := boundaries.Name(code); !ok || j > 0 && code == codes[j-1] {
				t.Fatal(i, code)
			}
			seen[code] = true
		}
		n += len(codes)
		t.Logf("education area %d intersects %d municipalities", i, len(codes))
	}
	// Reverse the operand order in the production indexed join.
	got, err := Join(t.Context(), store, Request{Left: Input{TableIDs: report.Boundaries}, Right: input, SpatialPredicate: "intersects"})
	if err != nil {
		t.Fatal(err)
	}
	if got.TotalPairs != n || got.Left.MatchedRows != len(seen) || got.Right.MatchedRows != len(data.rows) {
		t.Fatalf("audit found %d pairs and %d municipalities, join found %d and %d", n, len(seen), got.TotalPairs, got.Left.MatchedRows)
	}
	t.Logf("%d polygons, %d intersections, %d distinct municipalities", len(data.rows), n, len(seen))
}

func TestTerritoryIntersections(t *testing.T) {
	root := t.TempDir()
	id := territoryTable(t, root, `080023;East;"SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))"`, westTerritory)
	index, err := LoadTerritories(t.Context(), root, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		shape string
		codes []string
	}{
		{"POLYGON((1.5 41.5,2.5 41.5,2.5 41.8,1.5 41.5))", []string{"080018", "080023"}},
		{"POLYGON((1.5 41.5,2 41.5,2 41.8,1.5 41.5))", []string{"080018", "080023"}},
		{"POLYGON((1.25 41.25,1.35 41.25,1.35 41.3,1.25 41.25))", nil},
		{"POLYGON((3.1 41.2,3.2 41.2,3.2 41.4,3.1 41.2))", nil},
	} {
		k := &keyed{area: areaFromWKT(t, tc.shape)}
		got, err := index.Intersections(t.Context(), k)
		if err != nil || !slices.Equal(got, tc.codes) {
			t.Errorf("%s: got %v, %v", tc.shape, got, err)
		}
	}
	if _, err := index.Intersections(t.Context(), &keyed{point: Point{Lat: 41.5, Lon: 1.5}}); err == nil {
		t.Fatal("expected a polygon")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := index.Intersections(ctx, &keyed{area: areaFromWKT(t, areaSquare)}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
