package indicators

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

var comparisonRoles = []string{"scope", "municipality_code", "year", "month", "sector", "type", "exemption", "school", "program", "level", "district", "neighborhood", "fraction", "group", "chapter", "operation", "station", "sex", "emissions_scope", "emissions_source", "unit", "org", "economic", "technology"}

func sampleMode(s *SemanticSource) string {
	if s.indexed == nil {
		return ""
	}
	return cmp.Or(s.indexed.SampleMode, s.indexed.Route)
}

func codeColumn(id string) string {
	switch {
	case id == "consumption" || id == "natural_gas_consumption":
		return "cdmun"
	case isRentSeries(id):
		return "codi territorial"
	}
	return ""
}

func candidateTitle(s *SemanticSource, id string) bool {
	if isRentSeries(id) && s.Portal == "generalitat" && !hasPhrase(catalog.Normalize(s.Title), "per municipi") {
		return false
	}
	if a, ok := aggregates[id]; ok {
		return a.matches(s)
	}
	if _, limit := projectionKeys(id); limit > 0 {
		return titleMatches(catalog.Normalize(s.Title), id)
	}
	return true // Simple inferred projections must pass full schema admission.
}

func knownProjection(s *SemanticSource, id string) bool {
	if s.indexed == nil || s.Availability != "sampled" || s.PublisherField == "conflict" || s.Documentation != nil && s.Documentation.Status == "conflict" ||
		!candidateTitle(s, id) || !slices.ContainsFunc(s.Measures, func(m Measure) bool { return m.ID == id && m.Role == "measurement" }) {
		return false
	}
	switch sampleMode(s) {
	case "socrata", "ckan_datastore", "ods_records":
		return true
	}
	return false
}

// A projected region needs a verbatim published filter. A complete
// single-scope municipal CKAN record has no additional filter. Never send
// terms from the user or a filter constructed by padding an identifier.
func (p *acquisitionPlan) bind(place, id string, packs library) bool {
	if tag := aggregates[id].city; tag != "" {
		return tag == place && tag == p.source.Portal
	}
	b := p.base
	b.Request.Columns = p.page.Columns
	if town := municipalLabel(p.source); town != "" {
		_, observed := singlePlace(sampleWindow{Pages: []portals.Result{b}})
		return observed == place && town == place
	}
	var field, value string
	for _, row := range b.Rows {
		f, city := singlePlace(sampleWindow{Pages: []portals.Result{{Request: b.Request, Rows: []map[string]any{row}}}})
		if city == "" || city != place {
			continue
		}
		name := row[f].(string)
		if field != "" && (field != f || name != value) {
			return false
		}
		field, value = f, name
	}
	// Explicitly pinned pack names can locate territories outside a short
	// preview. Only use published Catalan packs against regional resources.
	if field == "" && p.source.Portal == "generalitat" {
		for _, pack := range packs {
			if placeKey(pack.Name) != place || len(pack.Code) != 5 || strings.Trim(pack.Code, "0123456789") != "" {
				continue
			}
			if k := codeColumn(id); k != "" && p.field(k) != "" {
				field, value = p.field(k), pack.Code
			} else {
				for _, col := range p.page.Columns {
					if fieldSemantic(col, "").ID == "municipality" {
						field, value = col, pack.Name
						if id == "reported_incidents" || id == "cat112_calls" {
							value = strings.ToUpper(value)
						}
					}
				}
			}
			break
		}
	}
	if field == "" || value == "" {
		return false
	}
	p.page.Filters = map[string]string{field: value}
	return true
}

func (e library) planAcquisition(ctx context.Context, root string, q FindQuery, entries []SemanticSource, inventory []sampleWindow, day string) (FoundSource, []acquisitionPlan, string, error) {
	views := catalogWindows(entries, inventory)
	anchors := slices.Clone(views)
	for i := range entries {
		if town := municipalLabel(&entries[i]); town != "" {
			anchors = append(anchors, sampleView{place: town})
		}
	}
	o := FoundSource{Request: q}
	o.interpret(anchors)
	id := o.Measurement
	if id == "" {
		return o, nil, cmp.Or(firstReason(o.Reasons), "measurement_required"), nil
	}
	if tag := aggregates[id].city; tag != "" {
		anchors = append(anchors, sampleView{place: tag})
	}
	var packs library
	if q.Place != "" {
		for _, p := range e {
			if placeKey(q.Place) == placeKey(p.Name) && p.Code != "" {
				anchors = append(anchors, sampleView{place: placeKey(p.Name)})
				packs = append(packs, p)
			}
		}
	}
	o = FoundSource{Request: q}
	o.interpret(anchors)
	var plans []acquisitionPlan
	pair, reason := linkedPair(entries, o.Place, id)
	if reason == "" {
		if len(o.Reasons) > 0 {
			return o, nil, o.Reasons[0], nil
		}
		for _, s := range pair {
			p := acquisitionPlan{source: s}
			if why, err := p.checkPin(ctx, root, id); err != nil || why != "" {
				return o, nil, why, err
			}
			plans = append(plans, p)
		}
		if why := municipalityFilter(&plans[0], &plans[1], id, o.Place); why != "" {
			return o, nil, why, nil
		}
	} else if reason == "no_reviewed_pair" {
		// Resolve additional places only from verified samples for this measure.
		// Read every plausible schema, subject to a bounded preflight. Never
		// select the best-looking subset of an ambiguous candidate collection.
		candidates := []acquisitionPlan{}
		checked := 0
		for i := range entries {
			s := &entries[i]
			if !knownProjection(s, id) {
				continue
			}
			if town := municipalLabel(s); town != "" && town != o.Place {
				continue
			}
			if s.indexed.Profile == nil {
				continue
			}
			fields := profileFields(s)
			if _, why := acquisitionProjection(s, id, fields); why != "" {
				continue
			}
			checked++
			if checked > 24 {
				return o, nil, "too_many_candidate_captures", nil
			}
			p := acquisitionPlan{source: s}
			if why, err := p.checkPin(ctx, root, id); err != nil {
				return o, nil, "", err
			} else if why != "" {
				continue
			}
			for _, row := range p.base.Rows {
				_, town := singlePlace(sampleWindow{Pages: []portals.Result{{Request: portals.Request{Columns: p.page.Columns}, Rows: []map[string]any{row}}}})
				if town != "" {
					anchors = append(anchors, sampleView{place: town})
				}
			}
			candidates = append(candidates, p)
		}
		o = FoundSource{Request: q}
		o.interpret(anchors)
		if len(o.Reasons) != 0 {
			return o, nil, o.Reasons[0], nil
		}
		if o.Measurement != id {
			return o, nil, "ambiguous_measurement", nil
		}
		for _, p := range candidates {
			if p.bind(o.Place, id, packs) {
				plans = append(plans, p)
			}
		}
		if len(plans) == 0 {
			return o, nil, "no_verified_projection", nil
		}
		if len(plans) > 8 {
			return o, nil, "too_many_candidates", nil
		}
	} else {
		return o, nil, reason, nil
	}

	if len(q.Directories) == 0 {
		return o, nil, "publisher_directories_required", nil
	}
	for i := range plans {
		p := &plans[i]
		monthly := slices.ContainsFunc(p.page.Columns, func(f string) bool {
			return fieldSemantic(f, "").ID == "month" || isRentSeries(id) && fieldKey(f) == "periode"
		})
		if o.Period != "all" && o.Period != "latest" && monthly != (len(o.Period) == 7) {
			return o, nil, "period_grain_mismatch", nil
		}
	}
	slices.SortFunc(plans, func(a, b acquisitionPlan) int {
		return cmp.Or(cmp.Compare(a.source.Portal, b.source.Portal), cmp.Compare(a.source.ID, b.source.ID))
	})
	for _, v := range o.discover(entries, views) {
		i := slices.IndexFunc(plans, func(p acquisitionPlan) bool { return p.source == v.source })
		if i < 0 {
			return o, nil, "additional_saved_candidates", nil
		}
		if why := plans[i].resume(v, id, ""); why != "" {
			return o, nil, why, nil
		}
	}
	need := false
	for i := range plans {
		_, missing := plans[i].next()
		need = need || missing > 0
	}
	if need {
		for _, p := range plans {
			for _, saved := range p.saved {
				if saved.Sources[1].AccessDate != day {
					return o, nil, "different_access_days", nil
				}
			}
		}
	}
	return o, plans, "", nil
}

func firstReason(reasons []string) string {
	if len(reasons) > 0 {
		return reasons[0]
	}
	return ""
}
