package indicators

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// A standalone projection proves what the publisher returned, never that
// the source outranks another publisher. Reuse the selector's exact decoder.
type VerifiedCandidate struct {
	Scope  string   `json:"scope"`
	Issues []string `json:"issues,omitempty"`
	Reference
	SampleIDs    []string      `json:"sample_ids"`
	Coverage     ValueCoverage `json:"window"`
	Unit         string        `json:"unit"`
	First        string        `json:"first_period"`
	Last         string        `json:"last_period"`
	Target       string        `json:"target_period"`
	TargetKeys   int           `json:"target_keys"`
	TargetUsable int           `json:"target_usable_keys"`
}

func (o *Acquisition) verifySingle(ctx context.Context, root string, p acquisitionPlan, inventory []sampleWindow) (string, error) {
	var view *sampleView
	for _, w := range catalogWindows([]SemanticSource{*p.source}, inventory) {
		if w.place == o.Place && slices.ContainsFunc(w.source.Measures, func(m Measure) bool {
			return m.ID == o.Measurement && m.Role == "measurement" && w.hasMeasure([]string{m.Field})
		}) {
			if view != nil {
				return "multiple_saved_windows", nil
			}
			view = &w
		}
	}
	if view == nil || len(view.window.IDs) != len(p.saved) {
		return "incomplete_verification", nil
	}
	plan, why := view.plan(o.Measurement)
	if why != "" {
		return why, nil
	}
	side := plan.input.ValueSide
	side.counts = isCountSeries(o.Measurement)
	m, err := valueMeasure(*p.source, o.Measurement, side)
	if err != nil {
		return "", err
	}
	a := selectionAxis{year: -1, month: -1, schoolYear: aggregates[o.Measurement].schoolYear}
	var keys []ValueKey
	for _, role := range comparisonRoles {
		name := plan.keys[role]
		if name == "" {
			continue
		}
		switch role {
		case "year":
			a.year = len(keys)
		case "month":
			a.month = len(keys)
			if isRentSeries(o.Measurement) {
				a.labels = rentPeriodEnds()
			} else if o.Measurement == "reus_wifi_connections" {
				a.labels = map[string]int{"Gener": 1, "Febrer": 2, "Març": 3, "Abril": 4, "Maig": 5, "Juny": 6, "Juliol": 7, "Agost": 8, "Setembre": 9, "Octubre": 10, "Novembre": 11, "Desembre": 12}
			}
		}
		keys = append(keys, ValueKey{Left: name})
	}
	if len(keys) == 0 || len(keys) > 5 || a.year < 0 {
		return "unsupported_selection_shape", nil
	}
	budget := int64(findSampleBytes)
	values, err := readValues(ctx, root, *p.source, m, side, keys, true, nil, &budget)
	if err != nil {
		return "", err
	}
	if values.More || values.Offset != 0 {
		return "partial_query", nil
	}
	if values.NoKey != 0 || values.Duplicates != 0 {
		return "ambiguous_keys", nil
	}
	r := VerifiedCandidate{Reference: p.source.Reference, SampleIDs: view.window.IDs, Coverage: values.ValueCoverage, Unit: m.Unit, Target: o.Result.Period}
	access := values.Pages[0].AccessDate
	periods := map[string]string{}
	for key := range values.cells {
		stamp, _, ok := a.decode(key)
		if !ok {
			return "invalid_period_keys", nil
		}
		if len(access) < len(stamp) || stamp > access[:len(stamp)] {
			return "future_observations", nil
		}
		periods[key] = stamp
		if r.First == "" || r.First > stamp {
			r.First = stamp
		}
		r.Last = max(r.Last, stamp)
	}
	if r.Target == "" || r.Target == "latest" {
		r.Target = r.Last
	}
	for key, period := range periods {
		if r.Target == "all" || r.Target == period {
			r.TargetKeys++
			if values.cells[key] != "" {
				r.TargetUsable++
			}
		}
	}
	if r.Coverage.Invalid == r.Coverage.Rows {
		return "invalid_values", nil
	}
	if p.base.Mode == "ckan_datastore" {
		if err := portals.CheckSampleOrder(ctx, root, r.SampleIDs); err != nil {
			return "", err
		}
	}
	r.Scope = "municipality"
	switch aggregates[o.Measurement].city {
	case "fgc", "sncf":
		r.Scope = "network"
	case "occitanie":
		r.Scope = "region"
	case "cnmc":
		r.Scope = "country"
	}
	if r.TargetKeys == 0 {
		r.Issues = append(r.Issues, "period_not_observed")
	} else if r.TargetUsable == 0 {
		r.Issues = append(r.Issues, "no_usable_target")
	} else if r.TargetUsable < r.TargetKeys {
		r.Issues = append(r.Issues, "partial_usable_coverage")
	}
	if r.Coverage.Invalid > 0 {
		r.Issues = append(r.Issues, "invalid_values")
	}
	if r.Coverage.Flagged > 0 {
		r.Issues = append(r.Issues, "quality_flags")
	}
	o.Standalone = &r
	return "", nil
}

func rentPeriodEnds() map[string]int {
	return map[string]int{"gener-març": 3, "abril-juny": 6, "gener-juny": 6, "juliol-setembre": 9, "gener-setembre": 9, "octubre-desembre": 12, "gener-desembre": 12}
}

func supportedOrder(ctx context.Context, root string, plans []acquisitionPlan, after FoundSource) (string, error) {
	if after.Selection == nil || len(after.Selection.Rows) != len(plans) {
		return "incomplete_verification", nil
	}
	if why := structuralFailure(after.Reasons); why != "" {
		return why, nil
	}
	for i, r := range after.Selection.Rows {
		p := plans[i]
		if r.ID != p.source.ID || len(r.SampleIDs) != len(p.saved) {
			return "unexpected_candidates", nil
		}
		if r.Window.Invalid == r.Window.Rows {
			return "invalid_values", nil
		}
		if p.base.Mode == "ckan_datastore" {
			if err := portals.CheckSampleOrder(ctx, root, r.SampleIDs); err != nil {
				return "", err
			}
		}
	}
	return "", nil
}

// A caller replaying select_source directly cannot drop a sector, a quality
// flag, a grouping rule or the publisher scope from a contextual measurement.
func verifyAggregateRequest(ctx context.Context, root string, q SelectionQuery, byID map[string]*SemanticSource) error {
	invalidPlan := invalid("expected the verified aggregate keys, grouping, filters and flags from find_source")
	if aggregates[q.Measurement].city != "" || len(q.TerritoryTableIDs) > 0 {
		return invalidPlan
	}
	var views []sampleView
	budget := int64(findSampleBytes)
	for _, c := range q.Candidates {
		s := byID[c.ID]
		if s == nil || !knownProjection(s, q.Measurement) {
			return invalidPlan
		}
		p := acquisitionPlan{source: s}
		if why, err := p.checkPin(ctx, root, q.Measurement); err != nil {
			return err
		} else if why != "" {
			return invalidPlan
		}
		w := sampleWindow{IDs: c.IDs}
		for _, id := range c.IDs {
			if err := charge(filepath.Join(root, "portal-samples", id+".json"), &budget); err != nil {
				return err
			}
			r, err := portals.ReadSample(ctx, root, id)
			if err != nil {
				return err
			}
			if len(r.Rows) == 0 || len(r.Sources) != 2 || !slices.Equal(r.Request.Columns, p.page.Columns) {
				return invalidPlan
			}
			w.Pages = append(w.Pages, r)
		}
		scope, place := singlePlace(w)
		if place == "" || len(views) > 0 && views[0].place != place {
			return invalidPlan
		}
		if town := municipalLabel(s); town != "" && town != place {
			return invalidPlan
		}
		for _, r := range w.Pages {
			if p.base.Mode == "ckan_datastore" && (len(r.Datasets) != 1 || !slices.Equal(p.base.Datasets[0].Fields, r.Datasets[0].Fields) || r.Total == nil) {
				return invalidPlan
			}
		}
		if p.base.Mode == "ckan_datastore" {
			if err := portals.CheckSampleOrder(ctx, root, c.IDs); err != nil {
				return err
			}
		}
		views = append(views, sampleView{source: s, scope: scope, place: place, window: w})
	}
	expected := SelectionQuery{CatalogID: q.CatalogID, Directories: q.Directories, Measurement: q.Measurement, Period: q.Period, Minimum: q.Minimum}
	if why := planWindows(&expected, views); why != "" || !reflect.DeepEqual(expected.Keys, q.Keys) || !reflect.DeepEqual(expected.Candidates, q.Candidates) || expected.IntegerCounts != q.IntegerCounts {
		return invalidPlan
	}
	return nil
}
