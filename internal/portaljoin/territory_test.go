package portaljoin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func territoryAudit(t *testing.T) (string, Request) {
	t.Helper()
	root := os.Getenv("CIVIC_BULK_AUDIT")
	if root == "" {
		t.Skip("set CIVIC_BULK_AUDIT to replay verified municipal boundaries and centres")
	}
	data, err := os.ReadFile(filepath.Join(root, "requests", "catalonia.json"))
	if err != nil {
		t.Fatal(err)
	}
	var q Request
	if err := json.Unmarshal(data, &q); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "store"), q
}

func TestTerritoriesCatalonia(t *testing.T) {
	store, q := territoryAudit(t)
	index, err := LoadTerritories(t.Context(), store, q.Right.TableIDs)
	if err != nil {
		t.Fatal(err)
	}
	centres, err := readTable(t.Context(), store, q.Left.TableID)
	if err != nil {
		t.Fatal(err)
	}
	if len(index.boundaries) != 947 || len(centres.rows) != len(index.boundaries) {
		t.Fatalf("unexpected coverage: %d boundaries, %d centres", len(index.boundaries), len(centres.rows))
	}
	coords := Candidate{Kind: "lat_lon", Fields: []string{"latitud", "longitud"}, CRS: spaceGeographic}
	seen := map[string]bool{}
	for i, r := range centres.rows {
		p, reason := parseSpace(r, coords)
		if reason != "" {
			t.Fatalf("centre %d: %s coordinates", i, reason)
		}
		code, why, err := index.locate(t.Context(), &keyed{point: p})
		if err != nil || why != "" || code != r["codi_municipi"] || seen[code] {
			t.Fatalf("centre %d: expected %v, got %q (%s), duplicate=%v, error=%v", i, r["codi_municipi"], code, why, seen[code], err)
		}
		if name, ok := index.Name(code); !ok || name == "" {
			t.Fatalf("missing municipality name for %s", code)
		}
		seen[code] = true
	}
	t.Logf("%d distinct centres matched their published municipality codes", len(seen))
}

func territoryTable(t *testing.T, root string, rows ...string) string {
	t.Helper()
	return installCSV(t, root, "municipalities", "codimuni;nommuni;the_geom\n"+strings.Join(rows, "\n")).ID
}

const westTerritory = `080018;West;"SRID=4326;POLYGON((1 41,2 41,2 42,1 42,1 41),(1.2 41.2,1.4 41.2,1.4 41.4,1.2 41.4,1.2 41.2))"`

func TestTerritoriesContainment(t *testing.T) {
	root := t.TempDir()
	a := territoryTable(t, root, westTerritory)
	b := territoryTable(t, root,
		`080023;East;"SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))"`,
		`080039;Overlap;"SRID=4326;POLYGON((2.5 41,3.5 41,3.5 42,2.5 42,2.5 41))"`)
	ids := []string{a, b}
	index, err := LoadTerritories(t.Context(), root, ids)
	if err != nil {
		t.Fatal(err)
	}
	ids[0] = ""
	index.IDs()[1] = ""
	if !slices.Equal(index.IDs(), []string{a, b}) {
		t.Fatal("index exposed mutable table IDs")
	}
	if name, ok := index.Name("080018"); !ok || name != "West" {
		t.Fatal(name, ok)
	}
	if _, ok := index.Name("08001"); ok {
		t.Fatal("unexpected partial code match")
	}
	point := func(x, y float64) keyed { return keyed{point: Point{Lon: x, Lat: y}} }
	polygon := func(s string) keyed { return keyed{area: areaFromWKT(t, s)} }
	for _, tc := range []struct {
		name         string
		k            keyed
		code, reason string
	}{
		{"interior", point(1.5, 41.5), "080018", ""},
		{"hole", point(1.3, 41.3), "", "outside_territories"},
		{"hole edge", point(1.2, 41.3), "", "boundary_or_crossing"},
		{"shared boundary", point(2, 41.5), "", "boundary_or_crossing"},
		{"outside", point(3.9, 41.5), "", "outside_territories"},
		{"unique interior on another edge", point(2.5, 41.5), "080023", ""},
		{"ambiguous", point(2.7, 41.5), "", "multiple_territories"},
		{"contained", polygon("POLYGON((1.5 41.5,1.8 41.5,1.8 41.8,1.5 41.8,1.5 41.5))"), "080018", ""},
		{"shares an edge", polygon("POLYGON((1.5 41.5,2 41.5,2 41.8,1.5 41.8,1.5 41.5))"), "080018", ""},
		{"ambiguous polygon", polygon("POLYGON((2.6 41.3,2.7 41.3,2.7 41.5,2.6 41.3))"), "", "multiple_territories"},
		{"equal polygon", polygon("POLYGON((2 41,3 41,3 42,2 42,2 41))"), "080023", ""},
		{"covers hole", polygon(areaSquare), "", "boundary_or_crossing"},
		{"crosses border", polygon("POLYGON((1.5 41.5,2.1 41.5,2.1 41.8,1.5 41.8,1.5 41.5))"), "", "boundary_or_crossing"},
		{"parts in different municipalities", polygon("MULTIPOLYGON(((1.5 41.5,1.8 41.5,1.8 41.8,1.5 41.5)),((2.1 41.5,2.2 41.5,2.2 41.8,2.1 41.5)))"), "", "boundary_or_crossing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, reason, err := index.locate(t.Context(), &tc.k)
			if err != nil || code != tc.code || reason != tc.reason {
				t.Fatalf("got %q (%s), %v; want %q (%s)", code, reason, err, tc.code, tc.reason)
			}
		})
	}
}

func TestTerritoriesIntegrity(t *testing.T) {
	root := t.TempDir()
	id := territoryTable(t, root, westTerritory)
	index, err := LoadTerritories(t.Context(), root, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := LoadTerritories(ctx, root, []string{id}); !errors.Is(err, context.Canceled) {
		t.Fatal("load ignored cancellation", err)
	}
	if _, _, err := index.locate(ctx, &keyed{point: Point{Lat: 41.5, Lon: 1.5}}); !errors.Is(err, context.Canceled) {
		t.Fatal("lookup ignored cancellation", err)
	}
	for name, ids := range map[string][]string{
		"empty":                   nil,
		"too many":                make([]string, 17),
		"invalid ID":              {"../outside"},
		"repeated partition":      {id, id},
		"missing geometry field":  {installCSV(t, root, "missing", "codimuni;nommuni\n080018;West").ID},
		"duplicate code":          {id, territoryTable(t, root, strings.Replace(westTerritory, "West", "Other", 1))},
		"conflicting check digit": {id, territoryTable(t, root, strings.Replace(westTerritory, "080018", "080019", 1))},
		"invalid code":            {territoryTable(t, root, strings.Replace(westTerritory, "080018", "990018", 1))},
		"missing name":            {territoryTable(t, root, strings.Replace(westTerritory, "West", "", 1))},
		"unknown CRS":             {territoryTable(t, root, strings.Replace(westTerritory, "SRID=4326;", "", 1))},
		"invalid polygon":         {territoryTable(t, root, westTerritory, `080023;East;"SRID=4326;POLYGON EMPTY"`)},
	} {
		if got, err := LoadTerritories(t.Context(), root, ids); err == nil || got != nil {
			t.Errorf("accepted %s", name)
		}
	}
	if _, _, err := index.locate(t.Context(), &keyed{}); err == nil {
		t.Fatal("accepted a missing point")
	}
	oversized := territoryTable(t, root, strings.Repeat(westTerritory+"\n", 2049))
	var failure *snapshot.Error
	if _, err := LoadTerritories(t.Context(), root, []string{oversized}); !errors.As(err, &failure) || failure.Code != "budget_exceeded" {
		t.Fatal("expected a row budget error", err)
	}
	path := filepath.Join(root, tableDir, id, "source")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadTerritories(t.Context(), root, []string{id}); !errors.As(err, &failure) || failure.Code != "digest_mismatch" || got != nil {
		t.Fatal("expected digest mismatch for modified source", err)
	}
}
