package indicators

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestInspectInput(t *testing.T) {
	tool := InspectTool()
	id := strings.Repeat("a", 64)
	root := t.TempDir()
	for _, extra := range []string{`,"offset":-1`, `,"limit":1001`, `,"url":"https://example.org"`, `,"sql":"*"`, `,"limit":0`, `,"catalog_id":"../bad"`, `,"capture_id":"x"`, ""} {
		_, err := tool.Run(root, []byte(`{"capture_id":"`+id+`"`+extra+`}`))
		inventoryCode(t, err, "invalid_request")
	}
}

func TestInspectCubeGroups(t *testing.T) {
	fields := []portals.Field{{Name: "YEAR", Type: "category"}, {Name: "CONCEPT", Type: "category"}, {Name: "value", Type: "number"}, {Name: "status", Type: "string"}, {Name: "YEAR_status", Type: "string"}}
	cell := func(year, concept string, value any) map[string]any {
		return map[string]any{"YEAR": year, "CONCEPT": concept, "CONCEPT_unit": map[string]any{"label": "count"}, "value": value, "label": "private", "address": "private"}
	}
	p := portals.Result{Mode: "jsonstat_cells", Datasets: []portals.Dataset{{Fields: fields}}, Rows: []map[string]any{cell("2024", "x", 0.), cell("2024", "x", nil), cell("2024", "x", 5.), cell("2024", "x", 8.), cell("2024", "x", 10.), cell("2023", "y", 2.)}}
	p.Rows[3]["status"] = "p"
	p.Rows[4]["YEAR_status"] = "s"
	o := Inspection{Request: InspectQuery{GroupBy: "YEAR"}, Profile: portalcatalog.Fields{Columns: []portalcatalog.Column{{Name: "value"}, {Name: "status"}, {Name: "YEAR_status"}}}}
	o.describe(p)
	if !slices.Equal(o.GroupOptions, []string{"CONCEPT", "YEAR"}) {
		t.Fatal(o.GroupOptions)
	}
	if err := o.summarize(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if len(o.Groups) != 2 || o.Measures[0].Minimum != nil || o.Measures[0].Maximum != nil {
		t.Fatal("combined different concepts", o)
	}
	g := o.Groups[1]
	n := g.Measures[0]
	if g.Key != "2024" || g.Rows != 5 || n.Numeric != 2 || n.Flagged != 2 || n.Missing != 1 || n.Invalid != 0 || *n.Minimum != 0 || *n.Maximum != 5 {
		t.Fatal(g)
	}
	raw, _ := json.Marshal(o)
	if strings.Contains(string(raw), "private") {
		t.Fatal("returned raw data")
	}
	p.Rows[0]["YEAR"] = "bad/code"
	o = Inspection{}
	o.describe(p)
	if slices.Contains(o.GroupOptions, "YEAR") {
		t.Fatal(o.GroupOptions)
	}
}

func TestInspectGeometryAndLimits(t *testing.T) {
	p := portals.Result{Mode: "arcgis_geojson", Rows: []map[string]any{{"geometry": map[string]any{"type": "LineString"}}, {"geometry": nil}, {"geometry": map[string]any{"type": "private"}}}}
	o := Inspection{Request: InspectQuery{GroupBy: "geometry"}, Profile: portalcatalog.Fields{Columns: []portalcatalog.Column{{Name: "geometry"}}}}
	o.describe(p)
	if o.Geometry["LineString"] != 1 || o.Geometry["unknown"] != 1 || o.Geometry["missing"] != 1 {
		t.Fatal(o)
	}
	if err := o.summarize(t.Context(), p); err != nil || len(o.Groups) != 3 {
		t.Fatal(o, err)
	}
	o = Inspection{Request: InspectQuery{GroupBy: "YEAR"}}
	p.Rows = nil
	for i := range 101 {
		p.Rows = append(p.Rows, map[string]any{"YEAR": string(rune('A'+i/26)) + string(rune('A'+i%26))})
	}
	inventoryCode(t, o.summarize(t.Context(), p), "budget_exceeded")
}

func TestInspectNumericChecks(t *testing.T) {
	var m InspectMeasure
	m.Field = "rain_mm"
	for _, value := range []any{"1.000", "2,1", "3", nil, json.Number("2.50"), "NaN", false} {
		m.add(map[string]any{"rain_mm": value}, false, false)
	}
	if m.Invalid != 4 || m.Numeric != 2 || m.Missing != 1 || m.Maximum != nil || m.Minimum != nil {
		t.Fatal(m)
	}
	p := portals.Result{Mode: "csv", Request: portals.Request{Columns: []string{"rain_mm"}}, Datasets: []portals.Dataset{{Fields: []portals.Field{{Name: "rain_mm"}, {Name: "quality_flag"}}}}}
	o := Inspection{Profile: portalcatalog.Fields{Columns: []portalcatalog.Column{{Name: "rain_mm"}}}}
	o.describe(p)
	if len(o.Measures) > 0 || !strings.Contains(o.Note, "quality field") {
		t.Fatal(o)
	}
}

func TestInspectIdentity(t *testing.T) {
	entry := structureEntry(t, "csv", "weather", map[string]any{"year": "2024", "rain_mm": 4})
	root := t.TempDir()
	pin, err := portalcatalog.Install(root, portalcatalog.Assemble([]portalcatalog.Entry{entry}))
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{Origin: "catalog", CatalogID: pin.CatalogID}
	cat, err := library(nil).semantic(t.Context(), root, SemanticQuery{Scope: scope})
	if err != nil || cat.Total != 1 {
		t.Fatal(cat, err)
	}
	source := cat.Rows[0].ID
	call := func(req string, want string) {
		t.Helper()
		_, err := InspectTool().Run(root, []byte(req))
		inventoryCode(t, err, want)
	}
	call(`{}`, "invalid_request")
	call(`{"source_id":"bad"}`, "invalid_request")
	call(`{"source_id":"`+source+`","capture_id":"`+entry.CaptureID+`"}`, "invalid_request")
	call(`{"source_id":"`+entry.CaptureID+`"}`, "invalid_request")
	// Resolving a real catalog identity still requires the parent bytes.
	call(`{"source_id":"`+source+`"}`, "capture_not_found")
	other := entry
	other.Title = "A different catalog"
	next, err := portalcatalog.Install(root, portalcatalog.Assemble([]portalcatalog.Entry{other}))
	if err != nil {
		t.Fatal(err)
	}
	call(`{"source_id":"`+source+`"}`, "invalid_request")
	call(`{"source_id":"`+source+`","catalog_id":"`+next.CatalogID+`"}`, "invalid_request")
	call(`{"source_id":"`+source+`","catalog_id":"`+pin.CatalogID+`"}`, "capture_not_found")
}

func TestInspectAutoGrouping(t *testing.T) {
	fields := []portals.Field{{Name: "YEAR", Type: "category"}, {Name: "CONCEPT", Type: "category"}, {Name: "time", Type: "category"}}
	p := portals.Result{Mode: "jsonstat_cells", Datasets: []portals.Dataset{{Fields: fields}}, Rows: []map[string]any{
		{"YEAR": "2024", "CONCEPT": "a", "time": "unverified"},
		{"YEAR": "2023", "CONCEPT": "b", "time": "unverified"},
	}}
	o := Inspection{Request: InspectQuery{GroupBy: "auto"}}
	o.describe(p)
	o.ResolvedGroup = o.chooseGroup(p)
	if o.ResolvedGroup != "CONCEPT" || slices.Contains(o.GroupOptions, "time") {
		t.Fatal(o)
	}
	if err := o.summarize(t.Context(), p); err != nil || len(o.Groups) != 2 || o.Groups[0].Key != "a" || o.Request.GroupBy != "auto" {
		t.Fatal(o, err)
	}
	p.Rows[1]["CONCEPT"] = "a"
	if key := o.chooseGroup(p); key != "YEAR" {
		t.Fatal(key)
	}
	p.Rows = p.Rows[:1]
	if key := o.chooseGroup(p); key != "" {
		t.Fatal(key)
	}
	p.Rows = nil
	for i := range 101 {
		p.Rows = append(p.Rows, map[string]any{"YEAR": string(rune('A'+i/26)) + string(rune('A'+i%26)), "CONCEPT": "a"})
	}
	if key := o.chooseGroup(p); key != "" {
		t.Fatal("unbounded grouping", key)
	}
}
