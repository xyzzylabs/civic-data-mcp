package indicators

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
)

func TestMeasurementDiscovery(t *testing.T) {
	root := t.TempDir()
	const day = "2026-01-02"
	dir := addDirectory(t, root, `{"dataset":[{"identifier":"a","publisher":{"name":"A"}},{"identifier":"b","publisher":{"name":"B"}}]}`, day)
	rows := []portalcatalog.Entry{
		{Portal: "town", DatasetID: "a", Title: "Electricity", URL: "https://data.example.org/a", AccessDate: day, Profile: &portalcatalog.Fields{Columns: []portalcatalog.Column{{Name: "Consum [kWh]"}, {Name: "area ha"}, {Name: "municipi"}}}, Status: "metadata_only"},
		{Portal: "town", DatasetID: "b", Title: "Consum de Gas", URL: "https://data.example.org/b", AccessDate: day, Profile: &portalcatalog.Fields{Columns: []portalcatalog.Column{{Name: "consumption kWh"}, {Name: "surface m²"}, {Name: "codi municipi"}}}, Status: "metadata_only"},
	}
	rec, err := portalcatalog.Install(root, portalcatalog.Assemble(rows))
	if err != nil {
		t.Fatal(err)
	}
	q := AuditQuery{Scope: Scope{CatalogID: rec.CatalogID, Directories: []string{dir}}, CrossOnly: true}
	cli := registered(t)
	run := func() Audit {
		t.Helper()
		raw, _ := json.Marshal(q)
		return cli.call(t, root, "audit_equivalence", string(raw)).(Audit)
	}
	if v := run(); v.Total != 0 {
		t.Fatal("unrelated names or schemas")
	}
	q.MatchMeasurements = true
	v := run()
	if v.Total != 1 || v.Rows[0].Verdict != "measurement_candidate" || v.Summary.Alignment.Matches != 2 || v.Inventory.MeasurementIDs["consumption"] != 2 || v.Inventory.UnitFamilies["m2"] != 2 {
		t.Fatal(v)
	}
	p := v.Rows[0]
	if p.Alignment[0].ID != "area" || p.Alignment[0].Units.Scale != "1/10000" || p.Alignment[0].Level != "same_key_level" || p.Alignment[1].Method.Status != "conflicting_hints" {
		t.Fatal(p.Alignment)
	}
	q.Left = p.Right.ID
	q.Measurement = "area"
	if v := run(); v.Summary.Alignment.Matches != 1 || v.Rows[0].Alignment[0].Units.Scale != "10000" {
		t.Fatal(v)
	}
	q.Measurement = ""
	q.UnitStatus, q.MethodStatus = "convertible", "conflicting_hints"
	if v := run(); v.Total != 0 || v.Summary.Pairs != 1 {
		t.Fatal("filters matched different fields", v)
	}
	q.UnitStatus = "same"
	if v := run(); v.Total != 1 || v.Digest != run().Digest {
		t.Fatal(v)
	}
	for _, bad := range []string{`{"unit_status":"bad"}`, `{"method_status":"bad"}`, `{"measurement":"!"}`, `{"territory_status":"unknown"}`, `{"territory_table_ids":["broken"]}`} {
		if _, err := cli["audit_equivalence"].Run(root, []byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestMeasurementAmbiguityAndContract(t *testing.T) {
	a := SemanticSource{}
	a.names([]string{"area ha", "surface m²", "temperature °C"})
	b := SemanticSource{}
	b.names([]string{"area m2", "temperature °F"})
	out := matchFields(mark(a), mark(b), "")
	if len(out) != 2 || out[0].Units.Status != "ambiguous" || out[0].LeftCount != 2 || out[0].LeftField != "" || out[1].Units.Scale != "5/9" || out[1].Units.Offset != "-160/9" {
		t.Fatal(out)
	}
	if methodAlias("mean") != "" || sameMethod("mean/v1", "mean-v1") || sameMethod("weighted arithmetic mean", "arithmetic mean") || sameMethod("mitjana aritmètica, 2021", "arithmetic mean") {
		t.Fatal("lossy method matching")
	}
	x := Definition{Indicator: "precipitation_mm", Origin: "pack", SourceUnit: "mm/h", Unit: "mm", Method: "model", Quality: "validated"}
	y := x
	y.SourceUnit = "mm"
	y.Method = "station"
	if got := reviewedMatch(x, y); got.Units.Status != "adapter_normalized" || got.Units.Scale != "" || got.Method.Status != "different_contract" {
		t.Fatal(got)
	}
}

func TestMethodTranslationsAndRevisions(t *testing.T) {
	root := t.TempDir()
	a := setupTable(t, root, "left", "area,year,duration\n01,2019,1\n01,2020,2\n01,2021,3\n", "min")
	b := setupTable(t, root, "right", "area,year,duration\n01,2019,60\n01,2020,120\n01,2021,180\n", "segons")
	a.TerritoryLevel, b.TerritoryLevel = "municipi", "municipio"
	a.Method, b.Method = "mitjana aritmètica", "arithmetic mean"
	v, err := verifyPair(t, root, a, b)
	if err != nil || v.Status != "equivalent_projection" || v.CommonTerritories != 1 || v.Equal != 3 {
		t.Fatal(v, err)
	}
	cli := registered(t)
	p := cli.call(t, root, "match_indicators", `{"source_key":"left","indicator":"duration","cross_publisher_only":true}`).(Page[Candidate])
	if len(p.Rows) != 1 || p.Rows[0].Match != "equivalent_definition" || p.Rows[0].Alignment.Method.Alias != "arithmetic_mean" || p.Rows[0].Alignment.Units.Scale != "1/60" {
		t.Fatal(p)
	}
	for reason, change := range map[string]func(*mapping){
		"quality_differs":         func(m *mapping) { m.Quality = "provisional" },
		"method_differs":          func(m *mapping) { m.Method = "weighted arithmetic mean" },
		"universe_differs":        func(m *mapping) { m.Universe = "Selected trips" },
		"clock_differs":           func(m *mapping) { m.Clock = "Europe/Madrid" },
		"territory_level_differs": func(m *mapping) { m.TerritoryLevel = "province" },
	} {
		c := b
		change(&c)
		v, err := verifyPair(t, root, a, c)
		if err != nil || v.Status != "contract_differs" || !slices.Contains(v.Reasons, reason) {
			t.Fatal(reason, v, err)
		}
	}
}
