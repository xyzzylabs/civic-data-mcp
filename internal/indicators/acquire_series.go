package indicators

import (
	"maps"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Some headings (total, habitatges, kg) only identify a measure in a
// particular publisher series. Do not assign their meaning globally.
type aggregateSeries struct {
	id, label, title, value string
	aliases, keys, extras   []string
	dimensions              map[string]string
	grouping                string
	schoolYear              bool
	unit, city              string
}

var aggregates = func() map[string]aggregateSeries {
	gas := aggregateSeries{id: "natural_gas_consumption", label: "Piped natural gas consumption (gross calorific value)", title: "consum de gas natural canalitzat", unit: "kWh", value: "consum kwh pcs",
		keys: []string{"any", "cdmun", "municipi", "sector", "consum kwh pcs", "observacions"}, dimensions: map[string]string{"sector": "sector"}}
	tax := aggregateSeries{id: "vacant_tax_dwellings", label: "Dwellings declared for the vacant housing tax", title: "impost sobre els habitatges buits", value: "habitatges",
		keys: []string{"any", "municipi", "exempt", "habitatges", "tenidors", "superficie util"}, extras: []string{"codi"}, dimensions: map[string]string{"exempt": "exemption"}}
	holders := tax
	holders.id, holders.label, holders.value = "vacant_tax_holders", "Holders on vacant housing tax returns", "tenidors"
	area := tax
	area.id, area.label, area.value, area.unit = "vacant_tax_area", "Useful area on vacant housing tax returns", "superficie util", "m2"
	degree := aggregateSeries{id: "disability_degree_total", label: "People with disabilities, total in the degree series", title: "persones amb discapacitat per grau", value: "total discapacitats", grouping: "dot",
		keys: []string{"any", "municipi", "total discapacitats"}, extras: []string{"codi", "total dones discapacitades", "total homes discapacitats"}}
	typ := degree
	typ.id, typ.label, typ.title, typ.value = "disability_type_total", "People with disabilities, total in the type series", "persones amb discapacitat per tipologia", "total persones discapacitades"
	typ.keys = []string{"any", "municipi", typ.value}
	for _, prefix := range []string{"dones ", "homes ", "total "} {
		for _, suffix := range []string{"75 percent i mes", "del 33 percent al 64 percent", "del 65 percent al 74 percent"} {
			degree.extras = append(degree.extras, prefix+suffix)
		}
		for _, suffix := range []string{"discapacitat auditiva", "discapacitat fisica", "discapacitat fisica motorica", "discapacitat fisica no motorica", "discapacitat fisica no desagregada", "discapacitat fisicaintel lectual", "discapacitat intel lectual", "discapacitat sordceguesa", "discapacitat visual", "invalidesa", "no consta", "transtorn mental"} {
			typ.extras = append(typ.extras, prefix+suffix)
		}
	}
	typ.extras = append(typ.extras, "total dones discapacitat fisica", "total homes discapacitat fisica")
	calls := aggregateSeries{id: "cat112_calls", label: "Operational calls handled by CAT112", title: "trucades operatives gestionades pel cat112", value: "trucades", keys: []string{"municipi", "any", "mes", "tipus", "trucades"}, dimensions: map[string]string{"tipus": "type"}}
	shops := aggregateSeries{id: "retail_establishments", label: "Retail establishments", title: "cens d establiments comercials", value: "establiments", keys: []string{"municipi", "any", "establiments"}}
	rent := aggregateSeries{id: "average_monthly_rent", label: "Average monthly rent", title: "preu mitja del lloguer d habitatges", unit: "EUR", value: "renda", keys: []string{"codi territorial", "nom territori", "any", "periode", "habitatges", "renda"}, extras: []string{"ambit territorial", "tram preus"}, dimensions: map[string]string{"periode": "month", "codi territorial": "territory"}}
	density := aggregateSeries{id: "neighborhood_density", label: "Population density by neighbourhood", city: "barcelona", title: "population density inhabitants ha of the city of barcelona", value: "densitat hab ha", unit: "person/ha",
		keys: []string{"any", "codi districte", "codi barri", "densitat hab ha", "poblacio", "superficie ha"}, extras: []string{"nom barri", "nom districte", "densitat neta hab ha", "superficie residencial ha"}, dimensions: map[string]string{"codi districte": "district", "codi barri": "neighborhood"}}
	pop := density
	pop.id, pop.label, pop.value, pop.unit = "neighborhood_population", "Population by neighbourhood", "poblacio", "count"
	waste := aggregateSeries{id: "collected_waste_mass", label: "Waste collected by fraction and group", city: "reus", title: "recollida de residus municipal", value: "kg", unit: "kg",
		keys: []string{"any", "mes", "fraccio", "grup", "kg"}, dimensions: map[string]string{"fraccio": "fraction", "grup": "group"}}
	income := aggregateSeries{id: "net_income_per_person", label: "Mean net income per person", city: "valencia", title: "renta por hogar y persona", unit: "EUR/person", value: "renta neta media por persona",
		keys: []string{"ano", "renta neta media por persona", "renta neta media por hogar"}, extras: []string{"renta bruta media por hogar", "renta bruta media por persona", "media de la renta por unidad de consumo", "mediana de la renta por unidad de consumo"}, dimensions: map[string]string{"ano": "year"}}
	household := income
	household.id, household.label, household.value, household.unit = "net_income_per_household", "Mean net income per household", "renta neta media por hogar", "EUR/household"
	series := []aggregateSeries{gas, tax, holders, area, degree, typ, calls, shops, rent, density, pop, waste, income, household}
	for _, v := range []struct{ id, label, col string }{
		{"housing_starts", "Housing starts", "iniciats totals"}, {"housing_completions", "Housing completions", "acabats totals"},
		{"protected_housing_starts", "Protected housing starts", "iniciats hpo"}, {"protected_housing_completions", "Protected housing completions", "acabats hpo"},
	} {
		title := "habitatges iniciats i acabats"
		if strings.HasSuffix(v.col, " hpo") {
			title = "habitatges amb proteccio oficial iniciats i acabats"
		}
		series = append(series, aggregateSeries{id: v.id, label: v.label, value: v.col, title: title, keys: []string{"any", "municipi", v.col}})
	}
	series = append(series, fixedSeries()...)
	series = append(series, extraSeries()...)
	out := map[string]aggregateSeries{}
	for _, a := range append(series, educationSeries()...) {
		if a.unit == "" {
			a.unit = "count"
		}
		out[a.id] = a
	}
	return out
}()

func isCountSeries(id string) bool {
	return id == "reported_incidents" || id == "dwellings" || aggregates[id].unit == "count"
}
func isRentSeries(id string) bool { return id == "dwellings" || id == "average_monthly_rent" }
func (a aggregateSeries) matches(s *SemanticSource) bool {
	return (a.city == "" || s.Portal == a.city) && hasPhrase(catalog.Normalize(s.Title), a.title)
}
func (a aggregateSeries) canonical(name string) string {
	k := fieldKey(name)
	if slices.Contains(a.aliases, k) {
		return a.value
	}
	return k
}

// Derive contextual annotations once from the entire pinned schema. Keep
// the generic catalog and unrelated discovery requests unchanged.
func annotateAggregates(entries []SemanticSource) {
	ids := slices.Sorted(maps.Keys(aggregates))
	for i := range entries {
		s := &entries[i]
		if s.indexed == nil || s.Availability != "sampled" {
			continue
		}
		title := catalog.Normalize(s.Title)
		for _, id := range ids {
			a := aggregates[id]
			if a.city != "" && s.Portal != a.city || !hasPhrase(title, a.title) {
				continue
			}
			for _, m := range s.Measures {
				if a.canonical(m.Field) != a.value || slices.ContainsFunc(s.Measures, func(prev Measure) bool { return prev.ID == a.id && prev.Field == m.Field }) {
					continue
				}
				s.Measures = append(s.Measures, Measure{ID: a.id, Field: m.Field, Role: "measurement", Basis: "series_schema", Label: a.label, Unit: a.unit})
			}
		}
	}
}

func (a aggregateSeries) project(s *SemanticSource, fields []portals.Field) (portals.ExpansionPage, string) {
	if !a.matches(s) {
		return portals.ExpansionPage{}, "unverified_series"
	}
	cols := make([]string, len(a.keys))
	for _, f := range fields {
		k := a.canonical(f.Name)
		i := slices.Index(a.keys, k)
		if i < 0 {
			if qualityField(f.Name) || sampleMode(s) == "ckan_datastore" && !aggregateExtra(k, false) && !slices.Contains(a.extras, k) {
				return portals.ExpansionPage{}, "unreviewed_schema"
			}
			continue
		}
		if cols[i] != "" {
			return portals.ExpansionPage{}, "ambiguous_field"
		}
		cols[i] = f.Name
	}
	if slices.Contains(cols, "") {
		return portals.ExpansionPage{}, "missing_projection_field"
	}
	return portals.ExpansionPage{Limit: 500, Columns: cols}, ""
}

func seriesPlace(s *SemanticSource, w sampleWindow) (string, string) {
	for _, a := range aggregates {
		if a.city != "" && a.matches(s) {
			return "", a.city
		}
	}
	return singlePlace(w)
}
