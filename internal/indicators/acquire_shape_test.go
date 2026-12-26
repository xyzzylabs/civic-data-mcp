package indicators

import (
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func shapeSource(route string, fields []portals.Field) *SemanticSource {
	s := &SemanticSource{indexed: &portalcatalog.Entry{Route: route}}
	for _, f := range fields {
		s.Measures = append(s.Measures, fieldSemantic(f.Name, f.Type))
	}
	return s
}

func TestInferredProjection(t *testing.T) {
	fields := []portals.Field{
		{Name: "observacions", Type: "Text"}, {Name: "mes", Type: "Number"}, {Name: "any", Type: "Number"},
		{Name: "nom_municipi", Type: "Text"}, {Name: "codi_municipi", Type: "Text"},
		{Name: "rain_mm", Type: "Number"}, {Name: "quality_flag", Type: "Text"},
	}
	want := []string{"nom_municipi", "codi_municipi", "any", "mes", "rain_mm", "observacions", "quality_flag"}
	for _, route := range []string{"socrata", "ckan_datastore"} {
		extra := portals.Field{Name: "wind_speed_kmh", Type: "Number"}
		if route == "ckan_datastore" {
			extra = portals.Field{Name: "_id", Type: "int"}
		}
		all := append(slices.Clone(fields), extra)
		s := shapeSource(route, all)
		p, why := inferredProjection(s, "precipitation", all)
		if why != "" || p.Limit != 120 || !slices.Equal(p.Columns, want) || len(p.Filters) > 0 || p.Offset != 0 {
			t.Fatal(route, why, p)
		}
		// Column order in metadata can change without altering a projection.
		slices.Reverse(all)
		rev, why := inferredProjection(s, "precipitation", all)
		if why != "" || !slices.Equal(p.Columns, rev.Columns) {
			t.Fatal(route, why, rev)
		}
	}
}

func TestInferredProjectionReview(t *testing.T) {
	fields := []portals.Field{{Name: "municipi", Type: "Text"}, {Name: "any", Type: "Number"}, {Name: "rain_mm", Type: "Number"}}
	for _, tc := range []struct{ name, kind string }{
		{"municipio", "Text"}, {"year", "Number"}, {"rainfall_cm", "Number"}, {"nom", "Text"}, {"gender", "Text"},
		{"sector", "Number"}, {"id", "Number"}, {"codi_municipi_centre", "Text"}, {"lat", "Number"},
		{"station_id", "Text"}, {"hour", "Number"}, {"unit", "Text"}, {"age", "Number"}, {"quality", "URL"},
	} {
		all := append(slices.Clone(fields), portals.Field{Name: tc.name, Type: tc.kind})
		if p, why := inferredProjection(shapeSource("socrata", all), "precipitation", all); why == "" || len(p.Columns) > 0 {
			t.Errorf("accepted %q", tc.name)
		}
	}
	for _, all := range [][]portals.Field{
		fields[1:], fields[:2], {fields[0], fields[2]},
		{fields[0], fields[1], {Name: "rain_mm", Type: "text"}},
		{fields[0], fields[1], {Name: "rain", Type: "Number"}},
		{fields[0], fields[1], {Name: "rain_mm", Type: "Number", Label: "rain_cm"}},
		{fields[0], fields[1], fields[2], {Name: "flag", Type: "Text"}, {Name: "note", Type: "Text"}, {Name: "estado", Type: "Text"}, {Name: "status", Type: "Text"}, {Name: "suppression", Type: "Text"}},
	} {
		if _, why := inferredProjection(shapeSource("socrata", all), "precipitation", all); why == "" {
			t.Error("accepted unclear series", all)
		}
	}
	all := append(fields, portals.Field{Name: "power_kw", Type: "Number"})
	if _, why := inferredProjection(shapeSource("ckan_datastore", all), "precipitation", all); why == "" {
		t.Fatal("unreviewed full record")
	}
	if _, why := inferredProjection(shapeSource("file", fields), "precipitation", fields); why == "" {
		t.Fatal("file route")
	}
}

func TestInferredAggregateCompanions(t *testing.T) {
	for _, tc := range []struct {
		title, id, value string
		companion        portals.Field
	}{
		{"Producció d’energia elèctrica. Dades agregades", "gross_production", "producci_bruta_kwh", portals.Field{Name: "consums_bombament_kwh", Type: "Number"}},
		{"Servei de consulta del Cens d'establiments comercials de Catalunya (CECC)", "sales_area", "superf_cie_de_venda_m2", portals.Field{Name: "mbit_territorial", Type: "Text"}},
	} {
		fields := []portals.Field{{Name: "municipi", Type: "Text"}, {Name: "any", Type: "Number"}, {Name: tc.value, Type: "Number"}, tc.companion}
		s := shapeSource("socrata", fields)
		s.Title = tc.title
		p, why := inferredProjection(s, tc.id, fields)
		if why != "" || !slices.Equal(p.Columns, []string{"municipi", "any", tc.value}) {
			t.Fatal(tc.id, why, p)
		}
		s.Title = "Unknown survey"
		if _, why := inferredProjection(s, tc.id, fields); why == "" {
			t.Fatal("reused an unrelated shape")
		}
	}
}
func TestInferredSampleMode(t *testing.T) {
	fields := []portals.Field{{Name: "commune", Type: "text"}, {Name: "annee", Type: "int"}, {Name: "rain_mm", Type: "double"}}
	s := shapeSource("ods_records", fields)
	p, why := inferredProjection(s, "precipitation", fields)
	if why != "" || p.Limit != 100 {
		t.Fatal(why, p)
	}
	fields = append(fields, portals.Field{Name: "_id", Type: "int"})
	s = shapeSource("ckan", fields)
	s.indexed.SampleMode = "ckan_datastore"
	if p, why := inferredProjection(s, "precipitation", fields); why != "" || p.Limit != 120 || len(p.Columns) != 3 {
		t.Fatal(why, p)
	}
	s.indexed.SampleMode = "csv"
	if _, why := inferredProjection(s, "precipitation", fields); why == "" {
		t.Fatal("non-DataStore CKAN resource")
	}
}
