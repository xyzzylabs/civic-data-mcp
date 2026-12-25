package indicators

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
)

func testBoundaries(t *testing.T, root string) []string {
	t.Helper()
	const body = `codimuni;nommuni;the_geom
080018;West;"SRID=4326;POLYGON((1 41,2 41,2 42,1 42,1 41))"
080023;East;"SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))"
`
	return []string{setupTable(t, root, "boundaries", body, "s").TableID}
}

func TestTerritoryResolution(t *testing.T) {
	root := t.TempDir()
	ids := testBoundaries(t, root)
	for _, bad := range [][]string{{ids[0], ids[0]}, {"../test"}, {strings.ToUpper(ids[0])}, make([]string, 17)} {
		if _, err := loadTerritoryIndex(t.Context(), root, bad); err == nil {
			t.Fatal("invalid index selection", bad)
		}
	}
	index, err := loadTerritoryIndex(t.Context(), root, ids)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		level, raw, expected string
	}{
		{"municipality", "08001", "080018"},
		{"municipi", "08001", "080018"},
		{"Municipio", "080018", "080018"},
		{"region", "080018", ""},
		{"city", "080018", ""},
		{"municipality", "080019", ""},
		{"municipality", "08003", ""},
		{"municipality", "80018", ""},
		{"municipality", "West", ""},
		{"municipality", "080018 ", ""},
	} {
		key, err := territoryKey(index, tc.level, tc.raw)
		if (err == nil) != (tc.expected != "") || key != tc.expected {
			t.Error(tc, key, err)
		}
		if key, err := territoryKey(nil, tc.level, tc.raw); key != tc.raw || err != nil {
			t.Error("raw keys changed", tc, key, err)
		}
	}
	if territoryLevel("municipal district") == territoryLevel("municipi") || territoryLevel("província") != territoryLevel("provincia") {
		t.Fatal("administrative level aliases")
	}
}

func TestTerritoryColumnPrecedence(t *testing.T) {
	row := map[string]any{
		"codi_municipi": "08001", "ine5": "08001", "municipi": "West",
		"codi_comarca": "03", "comarca": "South",
		"codi_provincia": "08", "provincia": "North",
	}
	for _, field := range []string{"ine5", "codi_municipi", "municipi", "codi_comarca", "comarca", "codi_provincia", "provincia"} {
		for range 32 {
			got := collectTerritories("aoc", []map[string]any{row}, nil)
			if got.field != field || got.ambiguous || got.unresolved != 0 {
				t.Fatalf("expected %q, got %+v", field, got)
			}
		}
		delete(row, field)
	}
}

func TestTerritorySampleEvidence(t *testing.T) {
	root := t.TempDir()
	index, err := loadTerritoryIndex(t.Context(), root, testBoundaries(t, root))
	if err != nil {
		t.Fatal(err)
	}
	type row = map[string]any
	type page = []row
	code := page{{"codi_municipi_5": "08001"}}
	id := page{{"Codi Municipi (IDESCAT)": "080018"}}
	areas := page{{"codi_municipi": "080018"}, {"codi_municipi": "080023"}, {"codi_municipi": "080018"}}
	for _, tc := range []struct {
		name          string
		x, y          page
		index         *territoryIndex
		status, basis string
		common        int
	}{
		{"no_index", code, id, nil, "different_systems", "raw_codes", 0},
		{"reviewed_keys", code, id, index, "same_keys", "verified_municipality_codes", 1},
		{"multiple", code, areas, index, "overlapping_keys", "verified_municipality_codes", 1},
		{"duplicates", id, append(id, id...), nil, "same_keys", "raw_codes", 1},
		{"no_overlap", id, page{{"ine6": "080023"}}, nil, "disjoint_keys", "raw_codes", 0},
		{"missing", id, append(areas, row{"codi_municipi": nil}), index, "partial_keys", "verified_municipality_codes", 1},
		{"names", page{{"municipality": "Aiguamúrcia"}}, page{{"nom_municipi": "aiguamurcia", "codi_comarca": "01"}}, index, "same_keys", "name_hints", 1},
		{"name_v_code", page{{"municipality": "West"}}, code, index, "different_systems", "", 0},
		{"entity_only", page{{"CODI_ENS": "08001", "codi_postal": "08001", "district_code": "01"}}, code, nil, "unknown", "", 0},
		{"level", id, page{{"nom_comarca": "West"}}, nil, "different_levels", "", 0},
		{"ambiguous", id, page{{"ine6": "080018", "ine5": "08002"}}, index, "ambiguous", "verified_municipality_codes", 0},
		{"corroborating", id, page{{"ine6": "080018", "ine5": "08001"}}, nil, "same_keys", "raw_codes", 1},
		{"province", page{{"province_code": "08"}}, page{{"codi_provincia": "08"}}, nil, "same_keys", "raw_codes", 1},
		{"country_system", code, page{{"code_commune": "08001"}}, index, "different_systems", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := collectTerritories("generalitat", tc.x, tc.index)
			y := collectTerritories("aoc", tc.y, tc.index)
			got := alignTerritories(x, y)
			if got.Status != tc.status || got.Basis != tc.basis || got.Common != tc.common {
				t.Fatalf("%+v", got)
			}
			rev := alignTerritories(y, x)
			if rev.Status != got.Status || rev.Common != got.Common || rev.LeftUnresolved != got.RightUnresolved || rev.LeftCount != got.RightCount {
				t.Fatal("asymmetric", rev, got)
			}
		})
	}
	for _, v := range []any{nil, 8001, 80018.0, json.Number("80018"), "8001", "80018", "080019", "080018 ", "N/A", "001234", ""} {
		x := collectTerritories("aoc", page{{"Codi municipi": v, "municipi": "West"}}, index)
		if len(x.keys) != 0 || x.unresolved != 1 || alignTerritories(x, x).Status != "unresolved" {
			t.Errorf("%v %+v", v, x)
		}
	}
	x := collectTerritories("idescat", page{{"MUN": "080018", "MUN_label": "West"}}, index)
	if x.field != "MUN" || len(x.keys) != 1 || collectTerritories("generalitat", page{{"mun": "080018"}}, index).field != "" {
		t.Fatal("ambiguous MUN handling", x)
	}
}

// Use two public sources with different code widths. Intersection
// means that some sampled municipality keys can be joined. Electricity and
// climate are distinct indicators, regardless of geographic overlap.
func TestTerritorySavedSources(t *testing.T) {
	municipal, portal := os.Getenv("CIVIC_IDESCAT_AUDIT"), os.Getenv("CIVIC_EXPANSION_AUDIT")
	if municipal == "" || portal == "" {
		t.Skip("set CIVIC_IDESCAT_AUDIT and CIVIC_EXPANSION_AUDIT for the municipal and catalog fixtures")
	}
	b, err := os.ReadFile(filepath.Join(municipal, "boundaries.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := json.Unmarshal(b, &ids); err != nil {
		t.Fatal(err)
	}
	index, err := loadTerritoryIndex(t.Context(), filepath.Join(municipal, "store"), ids)
	if err != nil || index == nil {
		t.Fatal("load boundaries", err)
	}
	root := filepath.Join(portal, "store")
	files, err := filepath.Glob(filepath.Join(root, "portal-catalogs", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal("expected one catalog", err)
	}
	cat, err := portalcatalog.ReadIndex(root, strings.TrimSuffix(filepath.Base(files[0]), ".json"))
	if err != nil {
		t.Fatal(err)
	}
	const castelldefels = "1568a6fe-022b-48ff-ad64-e4301b20b539"
	raw, verified := map[string]territorySample{}, map[string]territorySample{}
	for _, e := range cat.Entries {
		if e.Portal == "aoc" && e.DatasetID == castelldefels {
			page, err := portalcatalog.VerifiedPage(t.Context(), root, e)
			if err != nil {
				t.Fatal(err)
			}
			verified[castelldefels] = collectTerritories(page.Portal, page.Rows, index)
			continue
		}
		if e.Portal != "generalitat" || e.DatasetID != "nex3-7nnw" && e.DatasetID != "tqdx-tz5i" {
			continue
		}
		page, err := portalcatalog.VerifiedPage(t.Context(), root, e)
		if err != nil {
			t.Fatal(err)
		}
		// Socrata fetched a sixth row to detect pagination. It is not
		// evidence for this five-row selection.
		if len(page.Rows) != 5 || !page.More {
			t.Fatal("unexpected saved page size or pagination", e.DatasetID)
		}
		raw[e.DatasetID] = collectTerritories(page.Portal, page.Rows, nil)
		verified[e.DatasetID] = collectTerritories(page.Portal, page.Rows, index)
	}
	// This page labels its municipality but uses the four-character
	// code "8056". A missing leading zero cannot be assumed.
	short := verified[castelldefels]
	if len(short.keys) != 0 || short.unresolved != 5 || short.field != "Codi municipi" {
		t.Fatal("damaged municipality code was accepted or replaced by its name", short)
	}
	noIndex := alignTerritories(raw["nex3-7nnw"], raw["tqdx-tz5i"])
	check := alignTerritories(verified["nex3-7nnw"], verified["tqdx-tz5i"])
	if noIndex.Status != "different_systems" || check.Basis != "verified_municipality_codes" || check.Status != "overlapping_keys" || check.Common != 3 || check.LeftCount != 5 || check.RightCount != 5 {
		t.Fatal("unexpected saved sample evidence", noIndex, check)
	}
	t.Logf("ICAEN vs Meteocat, only the saved municipality keys: %+v", check)
}

func TestTerritoryMappedCrosswalk(t *testing.T) {
	root := t.TempDir()
	ids := testBoundaries(t, root)
	const header = "area,year,duration\n"
	const left = "08001,2019,1\n08001,2020,2\n08001,2021,3\n08002,2019,4\n08002,2020,5\n08002,2021,6\n"
	const right = "080018,2019,1\n080018,2020,2\n080018,2021,3\n080023,2019,4\n080023,2020,5\n080023,2021,6\n"
	a := setupTable(t, root, "left", header+left, "s")
	b := setupTable(t, root, "right", header+right, "s")
	a.TerritoryLevel, b.TerritoryLevel = "municipi", "municipality"
	check := func(a, b mapping, ids []string) (MappingCheck, error) {
		t.Helper()
		save(t, root, a, b)
		scope := Scope{Origin: "mapping"}
		entries, err := library(nil).semantic(t.Context(), root, SemanticQuery{Scope: scope})
		if err != nil || entries.Total != 2 {
			t.Fatal(entries, err)
		}
		q := AuditQuery{Scope: scope, Left: entries.Rows[0].ID, Right: entries.Rows[1].ID, Verify: true, CrossOnly: true, TerritoryTableIDs: ids}
		out, err := library(nil).audit(t.Context(), root, q)
		if err != nil {
			return MappingCheck{}, err
		}
		if len(out.Rows) != 1 || out.Rows[0].Mapping == nil {
			t.Fatal("missing verification", out)
		}
		return *out.Rows[0].Mapping, nil
	}
	raw, err := check(a, b, nil)
	if err != nil || raw.Status != "coverage_differs" || raw.Equal != 0 {
		t.Fatal("unexpected automatic truncation", raw, err)
	}
	verified, err := check(a, b, ids)
	if err != nil || verified.Status != "equivalent_projection" || verified.Equal != 6 || verified.TerritoryBasis != "verified_municipality_codes" {
		t.Fatal(verified, err)
	}
	q := CompareRequest{Indicator: a.Indicator, TerritoryTableIDs: ids, Baseline: Selection{SourceKey: "left", Territory: "080018"}, Comparison: Selection{SourceKey: "right", Territory: "08002"}}
	out, err := library(nil).compare(t.Context(), root, q)
	if err != nil || out.Status != "completed" || len(out.Rows) != 1 || out.Rows[0].Difference != 3 {
		t.Fatal(out, err)
	}
	q.Comparison.Territory = "08001"
	out, err = library(nil).compare(t.Context(), root, q)
	if err != nil || out.Status != "blocked" || len(out.Issues) != 1 || out.Issues[0] != "same_territory" || len(out.Rows) != 0 {
		t.Fatal(out, err)
	}
	for _, bad := range []string{"08001", "080019", "80018", "08003"} {
		c := setupTable(t, root, "bad", header+strings.Replace(right, "080018", bad, 1), "s")
		c.TerritoryLevel = "municipio"
		if _, err := check(a, c, ids); err == nil {
			t.Errorf("accepted ambiguous or unverified key %q", bad)
		}
	}
}
