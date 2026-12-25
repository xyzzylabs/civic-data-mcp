package indicators

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

type registry map[string]module.Tool

func registered(t *testing.T, files ...string) registry {
	t.Helper()
	var raw [][]byte
	for _, f := range files {
		b, err := os.ReadFile("../packs/" + f + ".json")
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, b)
	}
	lib, err := regions.DecodeAll(raw)
	if err != nil {
		t.Fatal(err)
	}
	r := registry{}
	for _, tool := range Tools(lib) {
		r[tool.Name] = tool
	}
	return r
}
func (r registry) call(t *testing.T, root, op, request string) any {
	t.Helper()
	result, err := r[op].Run(root, []byte(request))
	if err != nil {
		t.Fatal(op, err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var data any
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	out, err := r[op].Output.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = out.Validate(data); err != nil {
		t.Fatalf("%s output: %v", op, err)
	}
	return result
}
func setupTable(t *testing.T, root, key, body, unit string) mapping {
	t.Helper()
	p := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	pin := tables.TablePin{DatasetID: key, Format: "csv", SHA256: snapshot.Hash([]byte(body)), URL: "https://example.org/" + key, AccessDate: "2020-01-01"}
	data, _ := json.Marshal(pin)
	info, err := tables.ImportTable(root, p, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return mapping{SourceKey: key, TableID: info.ID, Publisher: key, Indicator: "duration", Label: "Mean time", TerritoryField: "area", TerritoryLevel: "region", PeriodField: "year", ValueField: "duration", Method: "method/v1", Universe: "Total trips", Quality: "validated", Grain: "year", Clock: "UTC", Start: "2019", End: "2022", Summary: "mean", Unit: unit}
}
func save(t *testing.T, root string, items ...mapping) {
	t.Helper()
	data, _ := json.Marshal(catalogFile{Version: "civic-indicators/v1", Mappings: items})
	if err := os.WriteFile(filepath.Join(root, "indicator-catalog.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

const (
	compare = `{"indicator":"duration","baseline":{"source_key":"a","territory":"01"},"comparison":{"source_key":"b","territory":"02"}}`
	match   = `{"indicator":"duration","source_key":"a","cross_publisher_only":true}`
)

func TestCalibratedPublisherComparison(t *testing.T) {
	root, r := t.TempDir(), registered(t)
	a := setupTable(t, root, "a", "area,year,duration\n01,2019,0\n01,2020,2\n01,2021,\n02,2020,70\n", "min")
	b := setupTable(t, root, "b", "area,year,duration\n02,2019,0\n02,2020,180\n02,2021,180\n", "s")
	save(t, root, a, b)
	p := r.call(t, root, "list_indicators", `{"limit":1}`).(Page[Definition])
	if p.Total != 2 || *p.Next != 1 || p.Rows[0].Unit != "s" || p.Rows[0].SourceUnit != "min" || p.Rows[0].MappingSHA == "" {
		t.Fatal(p)
	}
	m := r.call(t, root, "match_indicators", match).(Page[Candidate])
	if m.Total != 1 || !*m.Rows[0].Cross || m.Rows[0].Match != "equivalent_definition" || !slices.Contains(m.Rows[0].Reasons, "normalize_units") {
		t.Fatal(m)
	}
	v := r.call(t, root, "compare_territories", compare).(Comparison)
	if v.Status != "partial" || *v.Observed != 2 || v.Rows[0].Baseline != 60 || v.Rows[0].Comparison != 90 || v.Rows[0].Difference != 30 || v.Baseline.Coverage.Missing != 1 || v.Comparison.Coverage.Missing != 0 {
		t.Fatal(v)
	}
	req := v.Request
	req.Minimum = 3
	raw, _ := json.Marshal(req)
	failed := r.call(t, root, "compare_territories", string(raw)).(Comparison)
	if failed.Status != "blocked" || len(failed.Rows) != 0 || !slices.Contains(failed.Issues, "insufficient_joint_periods") {
		t.Fatal(failed)
	}
	path := filepath.Join(root, tables.TableDir, b.TableID, "source")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mutated"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := r["compare_territories"].Run(root, []byte(compare)); err == nil {
		t.Fatal("unverified table accepted")
	}
}
func TestMethodGuards(t *testing.T) {
	root, r := t.TempDir(), registered(t)
	a := setupTable(t, root, "a", "area,year,duration\n01,2019,0\n", "min")
	b := setupTable(t, root, "b", "area,year,duration\n02,2021,3\n", "s")
	for reason, alter := range map[string]func(*mapping){
		"clock_differs":              func(m *mapping) { m.Clock = "Europe/Madrid" },
		"method_differs":             func(m *mapping) { m.Method = "v2" },
		"territory_level_differs":    func(m *mapping) { m.TerritoryLevel = "city" },
		"unit_differs":               func(m *mapping) { m.Unit = "km" },
		"summary_differs":            func(m *mapping) { m.Summary = "sum" },
		"quality_differs":            func(m *mapping) { m.Quality = "unchecked" },
		"universe_differs":           func(m *mapping) { m.Universe = "Rail only" },
		"insufficient_joint_periods": func(m *mapping) {},
		"disjoint_windows":           func(m *mapping) { a.End = "2020"; m.Start = "2021" },
	} {
		t.Run(reason, func(t *testing.T) {
			copy := b
			alter(&copy)
			save(t, root, a, copy)
			v := r.call(t, root, "compare_territories", compare).(Comparison)
			if !slices.Contains(v.Issues, reason) || v.Status != "blocked" || len(v.Rows) > 0 {
				t.Fatal(v)
			}
		})
		a.End = "2022"
	}
}
func TestMalformedAndAmbiguous(t *testing.T) {
	r := registered(t)
	for _, val := range []string{"-Inf", "1e4", "3\n02,2020,4", "4\n02,2022,1"} {
		root := t.TempDir()
		a := setupTable(t, root, "a", "area,year,duration\n01,2020,1\n", "min")
		b := setupTable(t, root, "b", "area,year,duration\n02,2020,"+val+"\n", "s")
		save(t, root, a, b)
		if _, err := r["compare_territories"].Run(root, []byte(compare)); err == nil {
			t.Fatal("accepted ambiguous or invalid row")
		}
		save(t, root, a, a)
		if _, err := r["list_indicators"].Run(root, []byte("{}")); err == nil {
			t.Fatal("duplicate profile")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r["list_indicators"].RunContext(ctx, t.TempDir(), []byte("{}")); err == nil {
		t.Fatal("no cancellation")
	}
	for _, bad := range []string{`{"offset":-1}`, `{"month":"2025-14"}`, `{"offset":2147483648}`, `{"offset":1,"offset":2}`, `{"catalog_file":"some/path"}`} {
		if _, err := r["list_indicators"].Run(t.TempDir(), []byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
func TestLibraryBoundaries(t *testing.T) {
	root, r := t.TempDir(), registered(t, "barcelona", "catalonia/girona")
	p := r.call(t, root, "list_indicators", `{"city":"girona","month":"2025-04","comparison_only":true}`).(Page[Definition])
	if p.Total != 4 || p.Rows[0].Installed {
		t.Fatal(p)
	}
	m := r.call(t, root, "match_indicators", `{"indicator":"temperature_c","source_key":"girona-xema-2025-04","cross_publisher_only":true}`).(Page[Candidate])
	if m.Total != 3 || m.Rows[0].Match != "related_only" {
		t.Fatal(m)
	}
	v := r.call(t, root, "compare_territories", `{"indicator":"temperature_c","baseline":{"source_key":"girona-power-2025-04"},"comparison":{"source_key":"barcelona-power-2025-04"}}`).(Comparison)
	if v.Status != "blocked" || !slices.Contains(v.Issues, "installation_required") {
		t.Fatal(v)
	}
}
func TestIndicatorReleases(t *testing.T) {
	root := os.Getenv("CIVIC_DOMAIN_STORE")
	if root == "" {
		t.Skip("requires saved Catalan engineering releases")
	}
	r := registered(t, "barcelona", "catalonia/girona", "catalonia/badalona", "catalonia/sabadell")
	api := func(name, a, b string) Comparison {
		raw, _ := json.Marshal(CompareRequest{Indicator: name, Baseline: Selection{SourceKey: a}, Comparison: Selection{SourceKey: b}})
		return r.call(t, root, "compare_territories", string(raw)).(Comparison)
	}
	v := api("precipitation_mm", "girona-power-2025-04", "barcelona-power-2025-04")
	if v.Status != "completed" || *v.Observed != 720 || math.Abs(v.Rows[0].Difference-7.5) > 1e-8 {
		t.Fatal(v)
	}
	v = api("temperature_c", "girona-xema-2025-04", "badalona-xema-2025-04")
	if v.Status != "partial" || *v.Observed != 48 || *v.Shared != 720 {
		t.Fatal(v)
	}
	v = api("temperature_c", "sabadell-power-2025-04", "barcelona-power-2025-04")
	if v.Status != "blocked" || !slices.Contains(v.Issues, "identical_model_series") {
		t.Fatal(v)
	}
	v = api("school_centres", "girona-schools-2024", "badalona-schools-2024")
	if v.Status != "completed" || v.Rows[0].Baseline != 84 || v.Rows[0].Comparison != 116 {
		t.Fatal(v)
	}
	v = api("school_centres", "girona-schools-2024", "badalona-schools-2026")
	if v.Status != "blocked" || !slices.Contains(v.Issues, "edition_differs") {
		t.Fatal(v)
	}
}

func TestCatalogEvidenceGrades(t *testing.T) {
	root, r := t.TempDir(), registered(t)
	hash := snapshot.Hash([]byte("sample"))
	f := &portalcatalog.Fields{Columns: []portalcatalog.Column{{Name: "year", DeclaredType: "integer"}, {Name: "region", DeclaredType: "text"}, {Name: "value", DeclaredType: "numeric"}}}
	entries := []portalcatalog.Entry{
		{Portal: "a", DatasetID: "1", Title: "Centres sanitaris", Profile: f, CaptureID: hash},
		{Portal: "a", DatasetID: "2", Title: "Centres sanitaris"},
		{Portal: "b", DatasetID: "3", Title: "Centres Sanitaris"},
		{Portal: "c", DatasetID: "4", Title: "Centres sanitaris", Profile: f},
		{Portal: "d", DatasetID: "5", Title: "Regional health directory", CaptureID: hash},
		{Portal: "e", DatasetID: "6", Title: "Weather", Profile: f},
	}
	id, err := portalcatalog.Install(root, portalcatalog.Assemble(entries))
	if err != nil {
		t.Fatal(err)
	}
	q := `{"catalog_id":"` + id.CatalogID + `","portal":"a","dataset_id":"1"}`
	p := r.call(t, root, "match_indicators", q).(Page[Candidate])
	if p.Total != 3 || p.Rows[0].Match != "shared_artifact" || p.Rows[1].Match != "schema_candidate" || p.Rows[2].Match != "title_candidate" || p.Rows[2].Cross != nil || p.CatalogAnchor == nil {
		t.Fatal(p)
	}
	for _, raw := range []string{`{"portal":"a","dataset_id":"1"}`, q[:len(q)-1] + `,"indicator":"duration","source_key":"a"}`, q[:len(q)-1] + `,"cross_publisher_only":true}`} {
		if _, err := r["match_indicators"].Run(root, []byte(raw)); err == nil {
			t.Fatalf("invalid mode %s", raw)
		}
	}
}
func TestMappingLimits(t *testing.T) {
	r, root := registered(t), t.TempDir()
	a := setupTable(t, root, "a", "area,year,duration\n01,2019,0\n", "min")
	for _, change := range []func(*mapping){
		func(m *mapping) { m.Clock = "unknown" },
		func(m *mapping) { m.Unit = "degC"; m.Summary = "sum" },
		func(m *mapping) { m.ValueField = m.PeriodField },
		func(m *mapping) { m.Grain = "day"; m.Start = "1900-01-01"; m.End = "2025-01-01" },
		func(m *mapping) { m.Start = "2022" },
	} {
		b := a
		change(&b)
		save(t, root, b)
		if _, err := r["list_indicators"].Run(root, []byte("{}")); err == nil {
			t.Fatal("invalid catalog was accepted", b)
		}
	}
}
