package portaljoin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestDistrictsBarcelona(t *testing.T) {
	root := os.Getenv("CIVIC_BULK_AUDIT")
	if root == "" {
		t.Skip("set CIVIC_BULK_AUDIT to replay Barcelona districts and addresses")
	}
	raw, err := os.ReadFile(filepath.Join(root, "requests", "district.json"))
	if err != nil {
		t.Fatal(err)
	}
	var q Request
	if err := json.Unmarshal(raw, &q); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(root, "store")
	d, err := LoadDistricts(t.Context(), store, q.Right.TableID)
	if err != nil {
		t.Fatal(err)
	}
	if name, ok := d.Name("02"); !ok || name != "Eixample" {
		t.Fatal(name, ok)
	}
	_, towns := territoryAudit(t)
	municipalities, err := LoadTerritories(t.Context(), store, towns.Right.TableIDs)
	if err != nil {
		t.Fatal(err)
	}
	addresses, err := readTable(t.Context(), store, q.Left.TableID)
	if err != nil {
		t.Fatal(err)
	}
	c := Candidate{Kind: "lat_lon", Fields: []string{"latitud_wgs84", "longitud_wgs84"}, CRS: spaceGeographic}
	counts := map[string]int{}
	var assigned, missing, outside, conflicts int
	var inBarcelona, inBoth, conflictsInBoth int
	for i, r := range addresses.rows {
		p, why := parseSpace(r, c)
		if why == "missing" {
			missing++
			continue
		}
		if why != "" {
			t.Fatalf("address %d: %s coordinates", i, why)
		}
		k := &keyed{point: p}
		town, _, err := municipalities.locate(t.Context(), k)
		if err != nil {
			t.Fatal(err)
		}
		if town == "080193" {
			inBarcelona++
		}
		// Audit the district layer independently as well as after municipality selection.
		code, reason, err := d.locate(t.Context(), k)
		if err != nil {
			t.Fatal(err)
		}
		if reason == "outside_districts" {
			outside++
			continue
		}
		if reason != "" {
			t.Fatalf("address %d: %s", i, reason)
		}
		assigned++
		counts[code]++
		if code != r["districte"] {
			conflicts++
		}
		if town == "080193" {
			inBoth++
			if code != r["districte"] {
				conflictsInBoth++
			}
		}
	}
	t.Logf("%d inside Barcelona, %d also assigned a district, %d disagreements after both filters", inBarcelona, inBoth, conflictsInBoth)
	// The two publishers' contours differ near the city boundary. Test the
	// joint scope separately from the district-only reference calculation.
	if inBarcelona != 189658 || inBoth != 189625 || conflictsInBoth != 5 {
		t.Fatal("unexpected combined municipality and district scope")
	}
	refData, err := os.ReadFile(filepath.Join(root, "fixtures", "reference.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ref struct {
		Addresses, ValidPoints int
		PointsInDistricts      struct {
			Strict, Unmatched, SameCode int
			ByCode                      map[string]int
		}
	}
	if err := json.Unmarshal(refData, &ref); err != nil {
		t.Fatal(err)
	}
	want := ref.PointsInDistricts
	t.Logf("%d districts, %d assigned, %d missing, %d outside, %d disagreements with published codes", len(counts), assigned, missing, outside, conflicts)
	if !maps.Equal(counts, want.ByCode) || assigned != want.Strict || missing != ref.Addresses-ref.ValidPoints || outside != want.Unmatched || assigned-conflicts != want.SameCode {
		t.Fatal("address results differ from the Barcelona reference")
	}
}

func districtFixture() []Row {
	rows := make([]Row, 10)
	for i := range rows {
		rows[i] = Row{
			"Codi_Districte":  fmt.Sprintf("%02d", i+1),
			"nom_districte":   fmt.Sprintf("District %d", i+1),
			"geometria_wgs84": fmt.Sprintf("POLYGON((2.%02d 41.3,2.%02d 41.3,2.%02d 41.4,2.%02d 41.4,2.%02d 41.3))", i, i+1, i+1, i, i),
		}
	}
	return rows
}

func installDistrictFixture(t *testing.T, root, dataset string, rows []Row) string {
	t.Helper()
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "districts.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	pin, err := json.Marshal(TablePin{DatasetID: dataset, Format: "json", URL: "https://example.org/districts", AccessDate: "2025-01-02", SHA256: snapshot.Hash(data)})
	if err != nil {
		t.Fatal(err)
	}
	info, err := ImportTable(root, path, bytes.NewReader(pin))
	if err != nil {
		t.Fatal(err)
	}
	return info.ID
}

func TestDistrictsContainment(t *testing.T) {
	root := t.TempDir()
	rows := districtFixture()
	rows[9]["geometria_wgs84"] = rows[0]["geometria_wgs84"]
	id := installDistrictFixture(t, root, districtDatasetID, rows)
	d, err := LoadDistricts(t.Context(), root, id)
	if err != nil {
		t.Fatal(err)
	}
	if name, ok := d.Name("02"); !ok || name != "District 2" {
		t.Fatal(name, ok)
	}
	if _, ok := d.Name("2"); ok {
		t.Fatal("district codes require leading zeros")
	}
	point := func(x float64) keyed { return keyed{point: Point{Lon: x, Lat: 41.35}} }
	for _, tc := range []struct {
		k            keyed
		code, reason string
	}{
		{point(2.015), "02", ""},
		{point(2.005), "", "multiple_districts"},
		{point(2.02), "", "boundary_or_crossing"},
		{point(2.25), "", "outside_districts"},
		{keyed{area: areaFromWKT(t, "POLYGON((2.015 41.31,2.025 41.31,2.025 41.32,2.015 41.31))")}, "", "boundary_or_crossing"},
		{keyed{area: areaFromWKT(t, rows[2]["geometria_wgs84"].(string))}, "03", ""},
	} {
		code, why, err := d.locate(t.Context(), &tc.k)
		if code != tc.code || why != tc.reason || err != nil {
			t.Errorf("got %q (%s), %v, want %q (%s)", code, why, err, tc.code, tc.reason)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := LoadDistricts(ctx, root, id); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDistrictsIntegrity(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name  string
		field string
		value any
	}{
		{"duplicate", "Codi_Districte", "02"},
		{"numeric code", "Codi_Districte", 1},
		{"unknown code", "Codi_Districte", "11"},
		{"empty name", "nom_districte", " "},
		{"control in name", "nom_districte", "Bad\nname"},
		{"empty polygon", "geometria_wgs84", "POLYGON EMPTY"},
		{"wrong CRS", "geometria_wgs84", "SRID=25831;" + areaSquare},
	} {
		rows := districtFixture()
		rows[0][tc.field] = tc.value
		id := installDistrictFixture(t, root, districtDatasetID, rows)
		if got, err := LoadDistricts(t.Context(), root, id); err == nil || got != nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
	for _, id := range []string{"../invalid", installDistrictFixture(t, root, districtDatasetID, districtFixture()[:9]), installDistrictFixture(t, root, "other", districtFixture())} {
		if got, err := LoadDistricts(t.Context(), root, id); err == nil || got != nil {
			t.Errorf("accepted invalid table %s", id)
		}
	}
}
