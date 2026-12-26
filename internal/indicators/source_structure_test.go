package indicators

import (
	"reflect"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func structureEntry(t *testing.T, mode, id string, rows ...map[string]any) portalcatalog.Entry {
	t.Helper()
	d := portals.Dataset{ID: id}
	portal := "town"
	if mode == "jsonstat_cells" {
		portal = "idescat"
		for _, name := range []string{"YEAR", "SEX", "HOUR"} {
			d.Fields = append(d.Fields, portals.Field{Name: name, Type: "category"})
		}
	}
	p, err := portalcatalog.Profile(portals.Result{Portal: portal, Mode: mode, Datasets: []portals.Dataset{d}, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	return portalcatalog.Entry{Portal: portal, DatasetID: id, Title: id, Route: mode, SampleMode: mode, Status: "sampled", CaptureID: snapshot.Hash([]byte(id)), Rows: len(rows), Profile: &p}
}

func TestSourceStructureCatalog(t *testing.T) {
	root := t.TempDir()
	entries := []portalcatalog.Entry{
		structureEntry(t, "jsonstat_cells", "survey", map[string]any{"YEAR": "2024", "SEX": "F", "HOUR": "14", "value": 12}),
		structureEntry(t, "csv", "weather", map[string]any{"timestamp": "2024-06-01T12:00:00Z", "lat": 41.2, "lon": 2.1, "rain_mm": 4}),
		structureEntry(t, "csv", "floating", map[string]any{"timestamp": "2024-06-01T12:00:00", "rain_mm": 4}),
		{Portal: "town", DatasetID: "empty", Title: "empty", Route: "arcgis_geojson", Status: "empty"},
	}
	idx, err := portalcatalog.Install(root, portalcatalog.Assemble(entries))
	if err != nil {
		t.Fatal(err)
	}
	r := registered(t, "barcelona")
	call := func(req string) SemanticPage { return r.call(t, root, "semantic_catalog", req).(SemanticPage) }
	got := call(`{"structure":"all","limit":1}`)
	if got.Total != 4 || got.Next == nil || *got.Next != 1 || got.Structure.Profiled != 3 || got.Scope.CatalogID != idx.CatalogID {
		t.Fatal(got)
	}
	inv := got.Structure
	if inv.ByFeature["timestamp"] != 2 || inv.ByGrain["hour"] != 1 || inv.ByGrain["year"] != 1 || inv.ByTimeStatus["explicit_required"] != 1 || inv.ByFeature["space_time"] != 1 || inv.ByFeature["time_series"] != 2 || inv.ByFeature["unprofiled"] != 1 {
		t.Fatal(inv)
	}
	if got := call(`{"structure":"timestamp","sample_grain":"hour"}`); got.Total != 1 || got.Rows[0].Dataset != "weather" || !reflect.DeepEqual(got.Structure, inv) {
		t.Fatal(got)
	}
	if got := call(`{"sample_grain":"year"}`); got.Total != 1 || got.Rows[0].Dataset != "survey" || !slices.Equal(got.Rows[0].Structure.Dimensions, []string{"HOUR", "SEX"}) {
		t.Fatal(got)
	}
	mixed := call(`{"structure":"jsonstat","acquisition":"excluded"}`)
	if mixed.Total != 1 || mixed.Rows[0].Acquisition.Status != "unsupported_route" || !slices.Contains(mixed.Rows[0].Structure.Features, "multidimensional") || !reflect.DeepEqual(mixed.Structure, inv) {
		t.Fatal(mixed)
	}
	if got := call(`{"catalog_id":"` + idx.CatalogID + `"}`); got.Structure != nil || got.Rows[0].Structure != nil {
		t.Fatal("unrequested structure output")
	}
	if again := call(`{"structure":"all","limit":1}`); again.Digest != got.Digest {
		t.Fatal("unstable structure inventory")
	}
	for _, q := range []SemanticQuery{{Structure: "bad"}, {SampleGrain: "bad"}, {Scope: Scope{Origin: "table"}, Structure: "csv"}} {
		_, err := library(nil).semantic(t.Context(), root, q)
		inventoryCode(t, err, "invalid_request")
	}
}

func TestStructureRequiresJointCoverage(t *testing.T) {
	entry := structureEntry(t, "arcgis_geojson", "places",
		map[string]any{"year": "2023", "value": nil},
		map[string]any{"lat": 41.2, "lon": 2.1, "ine5": "08019", "municipi": "Barcelona"},
	)
	s := SemanticSource{Availability: entry.Status, CaptureID: entry.CaptureID, indexed: &entry}
	p := profileStructure(&s)
	if !automaticAxis(*p.Time) || !automaticAxis(*p.Space) || !automaticAxis(*p.Municipality) || !slices.Equal(p.Features, []string{"arcgis", "geographic", "geometry", "temporal"}) || len(p.Values) > 0 {
		t.Fatal(p)
	}
	entry = structureEntry(t, "geojson", "district", map[string]any{"district": "Centre", "district_code": "01", "count": 3})
	p = profileStructure(&s)
	if len(p.Geography) != 2 || slices.Contains(p.Features, "multidimensional") {
		t.Fatal("name and code duplicated a single axis", p)
	}
	entry = structureEntry(t, "geojson", "polygon", map[string]any{"geometry": map[string]any{"type": "Polygon", "coordinates": []any{[]any{[]any{2.1, 41.1}, []any{2.2, 41.1}, []any{2.2, 41.2}, []any{2.1, 41.1}}}}})
	p = profileStructure(&s)
	if !slices.Contains(p.Features, "polygon") {
		t.Fatalf("missing polygon %+v", p.Space)
	}
}
