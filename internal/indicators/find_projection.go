package indicators

import (
	"cmp"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// A window is a single saved projection, not a row-level search. A city
// mentioned in the title or in one row cannot make a regional query local.
type sampleView struct {
	source *SemanticSource
	window sampleWindow
	place  string
	scope  string
}

func (v sampleView) hasMeasure(fields []string) bool {
	for _, f := range fields {
		if slices.Contains(v.window.Pages[0].Request.Columns, f) {
			return true
		}
	}
	return false
}

func catalogWindows(entries []SemanticSource, windows []sampleWindow) []sampleView {
	type key struct{ portal, id, resource, day string }
	index := map[key]*SemanticSource{}
	for i := range entries {
		s := &entries[i]
		if s.indexed == nil || s.Availability != "sampled" {
			continue
		}
		index[key{s.Portal, s.Dataset, s.indexed.ResourceID, s.Date}] = s
	}
	var views []sampleView
	for _, window := range windows {
		p := window.Pages[0]
		q := p.Request
		s := index[key{q.Portal, q.DatasetID, q.ResourceID, p.Sources[0].AccessDate}]
		if s == nil {
			continue
		}
		v := sampleView{source: s, window: window}
		v.scope, v.place = seriesPlace(s, window)
		if v.place != "" {
			views = append(views, v)
		}
	}
	return views
}

func singlePlace(w sampleWindow) (string, string) {
	field, name := "", ""
	for _, column := range w.Pages[0].Request.Columns {
		if fieldSemantic(column, "").ID == "municipality" || fieldKey(column) == "nom territori" {
			if field != "" {
				return "", ""
			}
			field = column
		}
	}
	if field == "" {
		return "", ""
	}
	for _, p := range w.Pages {
		for _, row := range p.Rows {
			text, ok := row[field].(string)
			if !ok || !clean(text) || name != "" && text != name {
				return "", ""
			}
			name = text
		}
	}
	return field, placeKey(name)
}

func constantIdentifier(w sampleWindow, field string) bool {
	var code string
	for _, p := range w.Pages {
		for _, row := range p.Rows {
			id, ok := valueText(row[field])
			if !ok || !clean(id) || code != "" && code != id {
				return false
			}
			code = id
		}
	}
	return code != ""
}

func qualityField(field string) bool {
	switch fieldKey(field) {
	case "observacions", "observaciones", "observations", "notes", "note", "quality", "quality flag", "flag", "status", "estat", "estado", "suppression", "suppressed", "qualitat", "calidad":
		return true
	}
	return false
}

// Only the projected keys used by a reviewed shape may enter the comparison.
// Keep the original headings for exact replay of each publisher request.
type columnPlan struct {
	input SelectionInput
	keys  map[string]string
}

func (v sampleView) plan(measurement string) (columnPlan, string) {
	w := v.window
	first := w.Pages[0]
	columns := first.Request.Columns
	out := columnPlan{input: SelectionInput{ID: v.source.ID, ValueSide: ValueSide{IDs: w.IDs}}, keys: map[string]string{"scope": v.scope}}
	if !fixedUnitsOK(measurement, w) {
		return out, "incompatible_units"
	}
	if w.Ambiguous || len(w.IDs) > 8 {
		return out, "ambiguous_saved_pages"
	}
	for i, p := range w.Pages {
		if i > 0 {
			prev := w.Pages[i-1]
			if !prev.More || len(prev.Rows) != prev.Request.Limit || p.Request.Offset != prev.Request.Offset+len(prev.Rows) {
				return out, "noncontiguous_pages"
			}
		}
	}
	// Never compare a series already filtered to a sector, value or date
	// against a complete series. The only supported filters identify the place.
	for field, value := range first.Request.Filters {
		if field != v.scope && fieldSemantic(field, "").ID != "municipality_code" && fieldKey(field) != "codi territorial" {
			return out, "unsupported_filter"
		}
		if !slices.Contains(columns, field) {
			return out, "unverified_filter"
		}
		for _, page := range w.Pages {
			for _, row := range page.Rows {
				if cell, ok := valueText(row[field]); !ok || cell != value {
					return out, "unverified_filter"
				}
			}
		}
	}
	for _, m := range v.source.Measures {
		if qualityField(m.Field) && !slices.Contains(columns, m.Field) {
			return out, "quality_column_missing"
		}
		if m.Role == "measurement" && m.ID == measurement && slices.Contains(columns, m.Field) {
			if out.input.Field != "" {
				return out, "ambiguous_field"
			}
			out.input.Field = m.Field
		}
	}
	if out.input.Field == "" {
		return out, "measurement_not_projected"
	}
	for _, field := range columns {
		if field == v.scope || field == out.input.Field {
			continue
		}
		k := fieldKey(field)
		role := fieldSemantic(field, "").ID
		spec, reviewed := aggregates[measurement]
		dimension := spec.dimensions[k]
		switch {
		case qualityField(field):
			out.input.Flags = append(out.input.Flags, field)
			continue
		case dimension != "":
			role = dimension
		case role == "year", role == "month":
		case measurement == "natural_gas_consumption" && k == "cdmun":
			if !constantIdentifier(w, field) {
				return out, "ambiguous_municipality_code"
			}
			continue
		case reviewed && slices.Contains(spec.keys, k):
			// Companion values share a single query with this measurement.
			continue
		case role == "municipality_code":
			// Some portals serialize the code as a number, losing leading zeroes.
			// Keep the entire published municipal name. Do not repair the code.
			if measurement == "consumption" && k == "cdmun" {
				if !constantIdentifier(w, field) {
					return out, "ambiguous_municipality_code"
				}
				continue
			}
		case measurement == "consumption" && k == "codi sector":
			role = "sector"
		case measurement == "consumption" && k == "descripcio sector":
			continue
		case measurement == "reported_incidents" && role == "type":
			role = "type"
		case measurement == "dwellings" && k == "codi territorial":
			role = "territory"
		case measurement == "dwellings" && k == "periode":
			role = "month"
		case measurement == "dwellings" && k == "renda":
			continue
		case isWasteMeasure(measurement) && isWasteMeasure(role):
			continue
		default:
			return out, "unreviewed_dimension"
		}
		if out.keys[role] != "" {
			return out, "ambiguous_dimension"
		}
		out.keys[role] = field
	}
	if out.keys["year"] == "" || len(out.input.Flags) > 4 {
		return out, "unsupported_projection"
	}
	if err := v.conventions(measurement, &out); err != "" {
		return out, err
	}
	return out, ""
}

func isWasteMeasure(id string) bool {
	switch id {
	case "mass_per_resident_year", "mass_per_resident_day", "separate_collection_mass_per_resident_year":
		return true
	}
	return false
}

func (v sampleView) conventions(id string, p *columnPlan) string {
	title := catalog.Normalize(v.source.Title)
	input := &p.input
	if isRentSeries(id) && !candidateTitle(v.source, id) {
		return "unverified_geography"
	}
	if ambiguousElectricity(v.source, id, input.Field) {
		return "ambiguous_number_format"
	}
	counts := isCountSeries(id)
	spec, reviewed := aggregates[id]
	switch {
	case reviewed:
		if !spec.matches(v.source) || spec.canonical(input.Field) != spec.value {
			return "unverified_series"
		}
		for _, k := range spec.keys {
			if !slices.ContainsFunc(v.window.Pages[0].Request.Columns, func(f string) bool { return spec.canonical(f) == k }) {
				return "incomplete_projection"
			}
		}
		input.IntegerGrouping = spec.grouping
		if id == "average_monthly_rent" {
			if p.keys["territory"] == "" || p.keys["month"] == "" {
				return "unverified_geography"
			}
			p.keys["scope"] = p.keys["territory"]
			delete(p.keys, "territory")
		}
	case id == "consumption":
		if !titleMatches(title, id) || p.keys["sector"] == "" || len(input.Flags) == 0 || fieldKey(input.Field) != "consum kwh" {
			return "unverified_electricity_series"
		}
	case id == "reported_incidents":
		if !hasPhrase(title, "incidents operatius gestionats pel cat112") || fieldKey(input.Field) != "incidents" || p.keys["type"] == "" || p.keys["month"] == "" {
			return "unverified_count_basis"
		}
		if v.source.Portal == "aoc" && input.Field == "INCIDENTS" {
			input.IntegerGrouping = "dot"
		}
	case id == "dwellings":
		if !hasPhrase(title, "preu mitja del lloguer d habitatges") || fieldKey(input.Field) != "habitatges" || p.keys["territory"] == "" || fieldKey(p.keys["month"]) != "periode" {
			return "unverified_count_basis"
		}
		p.keys["scope"] = p.keys["territory"]
		delete(p.keys, "territory")
	case isWasteMeasure(id):
		if !titleMatches(title, id) || p.keys["municipality_code"] == "" {
			return "unverified_waste_series"
		}
	default:
		if fieldKey(v.scope) == "nom territori" {
			return "unverified_geography"
		}
	}
	if _, err := valueMeasure(*v.source, id, ValueSide{Field: input.Field, counts: counts}); err != nil {
		return "unsupported_numeric_unit"
	}
	if counts {
		return ""
	}
	// The two reviewed municipal waste routes use decimal commas in CKAN
	// and decimal points in Socrata. Never infer thousands grouping from data.
	if id == "average_monthly_rent" && v.source.Portal == "aoc" {
		// The two published CKAN schemas differ. One carries text codes and
		// decimal points. The numeric-code distribution uses decimal commas.
		input.Decimal = "dot"
		if len(v.window.Pages[0].Datasets) != 1 {
			return "unverified_schema"
		}
		for _, f := range v.window.Pages[0].Datasets[0].Fields {
			if fieldKey(f.Name) == "codi territorial" && f.Type == "numeric" {
				input.Decimal = "comma"
			}
		}
	} else if isWasteMeasure(id) && v.source.Portal == "aoc" {
		input.Decimal = "comma"
	} else if v.source.Portal == "generalitat" || id == "consumption" || reviewed {
		input.Decimal = "dot"
	}
	return ""
}

func planWindows(q *SelectionQuery, views []sampleView) string {
	slices.SortFunc(views, func(a, b sampleView) int {
		return cmp.Or(cmp.Compare(a.source.Portal, b.source.Portal), cmp.Compare(a.source.ID, b.source.ID))
	})
	var plans []columnPlan
	for i, v := range views {
		if i > 0 && v.source.ID == views[i-1].source.ID {
			return "multiple_saved_windows"
		}
		p, reason := v.plan(q.Measurement)
		if reason != "" {
			return reason
		}
		plans = append(plans, p)
		q.Candidates = append(q.Candidates, p.input)
	}
	q.IntegerCounts = isCountSeries(q.Measurement)
	for _, role := range comparisonRoles {
		key := SelectionKey{Scope: role == "scope"}
		for _, p := range plans {
			if field := p.keys[role]; field != "" {
				key.Fields = append(key.Fields, field)
			}
		}
		if len(key.Fields) == 0 {
			continue
		}
		if len(key.Fields) != len(plans) {
			return "different_dimensions"
		}
		if role == "year" || role == "month" {
			key.Period = role
		}
		if role == "month" && isRentSeries(q.Measurement) {
			// Preserve the quarter and year-to-date labels as distinct exact keys.
			key.MonthEnds = rentPeriodEnds()
		}
		q.Keys = append(q.Keys, key)
	}
	if q.Period != "all" && q.Period != "latest" && (len(q.Period) == 7) != (plans[0].keys["month"] != "") {
		return "period_grain_mismatch"
	}
	if _, err := q.validate(); err != nil {
		return "unsupported_selection_shape"
	}
	return ""
}
