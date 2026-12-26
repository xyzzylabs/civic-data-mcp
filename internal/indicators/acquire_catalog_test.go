package indicators

import (
	"reflect"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestAggregateIntent(t *testing.T) {
	for _, c := range []struct{ q, id string }{
		{"Natural gas consumption by sector in Castelldefels", "natural_gas_consumption"},
		{"Потребление природного газа в Castelldefels", "natural_gas_consumption"},
		{"Consum de gas natural a Castelldefels", "natural_gas_consumption"},
		{"Consumo de gas natural en Castelldefels", "natural_gas_consumption"},
		{"Lloguer mitjà mensual a Castelldefels", "average_monthly_rent"},
		{"Trucades operatives CAT112 a Castelldefels", "cat112_calls"},
		{"Vacant housing tax area in Castelldefels", "vacant_tax_area"},
	} {
		got := intentFor(FindQuery{Question: c.q})
		if got.Measurement != c.id || got.Place != "castelldefels" || len(got.Reasons) != 0 {
			t.Errorf("%s: %+v", c.q, got)
		}
	}
	for _, q := range []string{"Natural gas consumption and electricity consumption in Castelldefels", "Natural gas consumption in Castelldefels for large factories", "Vacant housing tax area in Castelldefels and Sant Vicenç dels Horts"} {
		if got := intentFor(FindQuery{Question: q}); len(got.Reasons) == 0 {
			t.Errorf("accepted ambiguous request %s", q)
		}
	}
}

func TestAcquisitionInventory(t *testing.T) {
	s := SemanticSource{Availability: "sampled", CaptureID: "sample", Reference: Reference{Title: "Impost sobre els habitatges buits"}, indexed: &portalcatalog.Entry{Route: "ckan_datastore", Profile: &portalcatalog.Fields{}}}
	for _, name := range []string{"any", "municipi", "exempt", "habitatges", "tenidors", "superficie_util"} {
		s.indexed.Profile.Columns = append(s.indexed.Profile.Columns, portalcatalog.Column{Name: name, DeclaredType: "text"})
		s.Measures = append(s.Measures, fieldSemantic(name, "text"))
	}
	s.Portal = "aoc"
	rows := []SemanticSource{s, {}}
	inv := acquisitionInventory(rows)
	before := slices.Clone(rows[0].Measures)
	if inv.ByStatus["eligible"] != 1 || inv.ByStatus["no_sample"] != 1 || inv.ByPortal["aoc"] != 1 || !slices.Equal(rows[0].Acquisition.Measurements, []string{"vacant_tax_area", "vacant_tax_dwellings", "vacant_tax_holders"}) {
		t.Fatal(inv, rows[0].Acquisition)
	}
	if !reflect.DeepEqual(inv, acquisitionInventory(rows)) || !reflect.DeepEqual(before, rows[0].Measures) {
		t.Fatal("unstable contextual measurements")
	}
	s.indexed.Profile.Columns = append(s.indexed.Profile.Columns, portalcatalog.Column{Name: "unreviewed_key"})
	if a := profileAcquisition(&rows[0]); a.Status != "no_safe_projection" {
		t.Fatal(a)
	}
	s.indexed.SampleMode = "file"
	if a := profileAcquisition(&rows[0]); a.Status != "unsupported_route" {
		t.Fatal(a)
	}
}

func TestAcquisitionScopeAndFormats(t *testing.T) {
	s := &SemanticSource{Reference: Reference{Title: "Preu mitjà del lloguer d'habitatges per comarca"}}
	s.Portal = "generalitat"
	for _, id := range []string{"average_monthly_rent", "dwellings"} {
		if candidateTitle(s, id) {
			t.Fatal("supramunicipal rental series", id)
		}
	}
	s.Portal = "aoc"
	if _, why := acquisitionProjection(s, "consumption", []portals.Field{{Name: "Consum [kWh]"}}); why != "ambiguous_number_format" {
		t.Fatal(why)
	}
	s.Portal = "fgc"
	p := acquisitionPlan{source: s}
	if p.bind("barcelona", "fgc_carbon_footprint", nil) || !p.bind("fgc", "fgc_carbon_footprint", nil) {
		t.Fatal("network scope")
	}
	if err := verifyAggregateRequest(t.Context(), t.TempDir(), SelectionQuery{Measurement: "fgc_carbon_footprint"}, nil); err == nil {
		t.Fatal("allowed a municipal comparison for a network aggregate")
	}
	for id, spec := range aggregates {
		for _, role := range spec.dimensions {
			if !slices.Contains(comparisonRoles, role) && !(role == "territory" && isRentSeries(id)) {
				t.Errorf("unmapped dimension %s in %s", role, id)
			}
		}
	}
}

func TestAcquisitionCatalogDefaults(t *testing.T) {
	root := t.TempDir()
	r := registered(t, "barcelona")
	pin, err := portalcatalog.Install(root, portalcatalog.Assemble([]portalcatalog.Entry{{Portal: "town", DatasetID: "a", Title: "Totals", URL: "https://data.example.org/a", AccessDate: "2025-01-02", Status: "metadata_only"}}))
	if err != nil {
		t.Fatal(err)
	}
	p := r.call(t, root, "semantic_catalog", `{"acquisition":"excluded"}`).(SemanticPage)
	if p.Scope.Origin != "catalog" || p.Scope.CatalogID != pin.CatalogID || p.Total != 1 || p.Acquisition.ByStatus["no_sample"] != 1 {
		t.Fatal(p)
	}
	if got := r.call(t, root, "semantic_catalog", `{"acquisition":"eligible"}`).(SemanticPage); got.Total != 0 || !reflect.DeepEqual(got.Acquisition, p.Acquisition) {
		t.Fatal(got)
	}
	for _, origin := range []string{"pack", "directory", "table"} {
		_, err := library(nil).semantic(t.Context(), root, SemanticQuery{Acquisition: "all", Scope: Scope{Origin: origin}})
		inventoryCode(t, err, "invalid_request")
	}
	_, err = portalcatalog.Install(root, portalcatalog.Assemble([]portalcatalog.Entry{{Portal: "town", DatasetID: "b", Title: "Other", URL: "https://data.example.org/b", AccessDate: "2025-01-02", Status: "metadata_only"}}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = library(nil).semantic(t.Context(), root, SemanticQuery{Acquisition: "all"})
	inventoryCode(t, err, "invalid_request")
}
