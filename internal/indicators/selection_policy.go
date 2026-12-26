package indicators

import (
	"context"
	"maps"
	"slices"
)

// Distinct observed keys are the only denominator available from saved
// responses. Never invent a missing month or treat a suppressed cell as zero.
func evaluateSources(ctx context.Context, q SelectionQuery, a selectionAxis, src []selectionSource) (SourceSelection, error) {
	o := SourceSelection{Version: "source-selection/v1", Request: q, Status: "review_required", Total: len(src), Target: q.Period,
		Note: "Only the supplied windows and measurement are compared. Completeness uses the observed union, not the expected population. Publisher links identify lineage, not independent votes. Check definitions and scope. No rows are filled or merged."}
	if q.Period == "latest" {
		o.Target = ""
	}
	if q.IntegerCounts {
		addReason(&o.Warnings, "operator_declared_counts")
	}
	population := map[string]bool{}
	seen := map[string]int{}
	day := ""
	for i := range src {
		s := &src[i]
		v := s.values
		r := Choice{Reference: s.source.Reference, Edition: s.source.Edition, Role: "unresolved", Unit: s.measure.Unit, Window: v.ValueCoverage, SampleIDs: q.Candidates[i].IDs}
		if err := ctx.Err(); err != nil {
			return SourceSelection{}, err
		}
		switch {
		case len(v.Pages) == 0 || v.Pages[0].AccessDate == "":
			addReason(&o.Reasons, "missing_access_day")
		case i == 0:
			day = v.Pages[0].AccessDate
		case day != v.Pages[0].AccessDate:
			addReason(&o.Reasons, "different_access_days")
		}
		if v.More || v.Offset != 0 {
			addReason(&o.Reasons, "partial_query")
			addReason(&r.Issues, "partial_query")
		}
		if v.NoKey != 0 || v.Duplicates != 0 {
			addReason(&o.Reasons, "ambiguous_keys")
			addReason(&r.Issues, "ambiguous_keys")
		}
		if v.Flagged > 0 {
			addReason(&o.Warnings, "quality_flags")
		}
		if v.Missing > 0 || v.Invalid > 0 {
			addReason(&o.Warnings, "missing_or_invalid_values")
		}
		if s.source.Publisher == "" || s.source.PublisherField == "conflict" || s.source.Documentation == nil || s.source.Documentation.Status == "conflict" {
			addReason(&o.Reasons, "unverified_publisher")
		}
		for key := range v.cells {
			seen[key]++
		}
		s.periods = map[string]string{}
		s.scopes = map[string]string{}
		groups, ends := map[string]bool{}, map[string]bool{}
		for key, val := range v.cells {
			period, group, ok := a.decode(key)
			if !ok {
				addReason(&o.Reasons, "invalid_period_keys")
				addReason(&r.Issues, "invalid_period_keys")
				continue
			}
			s.periods[key] = period
			s.scopes[key] = group
			groups[group] = true
			ends[period] = true
			if r.First == "" || period < r.First {
				r.First = period
			}
			r.Last = max(r.Last, period)
			if val != "" {
				r.Usable++
				r.LastUsable = max(r.LastUsable, period)
			}
		}
		if i > 0 && !maps.Equal(population, groups) {
			addReason(&o.Reasons, "different_scope")
		}
		maps.Copy(population, groups)
		if len(v.Pages) > 0 && len(v.Pages[0].AccessDate) >= len(r.Last) && r.Last > v.Pages[0].AccessDate[:len(r.Last)] {
			addReason(&o.Reasons, "future_observations")
			addReason(&r.Issues, "future_observations")
		}
		r.Periods = len(ends)
		if q.Period == "latest" {
			o.Target = max(o.Target, r.Last)
		}
		o.Rows = append(o.Rows, r)
	}

	observed, usable := map[string]bool{}, map[string]bool{}
	for i, s := range src {
		r := &o.Rows[i]
		groups := map[string]bool{}
		for key := range s.values.cells {
			if seen[key] == 1 {
				r.Window.Only++
			}
		}
		for key, period := range s.periods {
			if o.Target != "all" && o.Target != period {
				continue
			}
			r.TargetKeys++
			if s.values.flaggedKeys[key] {
				r.TargetFlagged++
			}
			observed[key] = true
			if s.values.cells[key] != "" {
				usable[key] = true
				groups[s.scopes[key]] = true
				r.TargetUsable++
			}
		}
		r.TargetExcluded = r.TargetKeys - r.TargetUsable
		if r.TargetKeys == 0 {
			addReason(&r.Issues, "target_absent")
		} else if r.TargetUsable == 0 {
			addReason(&r.Issues, "no_usable_target")
		}
		if !maps.Equal(groups, population) {
			addReason(&r.Issues, "incomplete_target_scope")
		}
	}
	o.Observed = len(observed)
	if len(observed) == 0 {
		addReason(&o.Reasons, "period_not_observed")
	} else if len(usable) == 0 {
		addReason(&o.Reasons, "no_usable_target")
	}

	// A strict preference requires one origin referenced by all copies.
	// The operator cannot turn an additional mirror into a deciding vote.
	incoming := make([]int, len(src))
	for i := range src {
		for j := i + 1; j < len(src); j++ {
			if err := ctx.Err(); err != nil {
				return SourceSelection{}, err
			}
			f := o.compareSources(src[i], src[j], observed)
			if f == nil {
				continue
			}
			switch f.Downstream {
			case "left":
				incoming[j]++
			case "right":
				incoming[i]++
			default:
				addReason(&o.Reasons, "circular_reference")
			}
		}
	}
	origin := slices.Index(incoming, len(src)-1)
	if origin < 0 {
		addReason(&o.Reasons, "no_common_upstream")
	} else {
		for i := range o.Rows {
			r := &o.Rows[i]
			r.Role = "republisher"
			if i == origin {
				r.Role = "upstream"
				continue
			}
			for k := range src[origin].values.flaggedKeys {
				if observed[k] && src[i].values.cells[k] != "" {
					addReason(&r.Issues, "upstream_flagged")
					break
				}
			}
		}
	}
	var eligible []int
	for i := range o.Rows {
		r := &o.Rows[i]
		r.TargetAbsent = o.Observed - r.TargetKeys
		if r.TargetUsable*100 < q.Minimum*o.Observed {
			addReason(&r.Issues, "below_minimum_coverage")
		}
		// Do not discard usable observations just to get a later timestamp.
		if r.TargetUsable < len(usable) {
			addReason(&r.Issues, "missing_usable_keys")
		}
		r.Eligible = len(r.Issues) == 0
		if r.Eligible {
			eligible = append(eligible, i)
		}
	}
	if len(eligible) == 0 {
		addReason(&o.Reasons, "no_candidate_covers_target")
	}
	if len(o.Reasons) != 0 {
		return o, nil
	}
	winner := origin
	if slices.Contains(eligible, origin) {
		if len(eligible) > 1 {
			addReason(&o.Reasons, "upstream_preferred_on_equal_coverage")
		}
	} else if len(eligible) == 1 {
		winner = eligible[0]
		addReason(&o.Warnings, "republisher_selected")
	} else {
		addReason(&o.Reasons, "indistinguishable_copies")
		return o, nil
	}
	o.SelectedID = src[winner].source.ID
	o.Status = "selected"
	if o.Rows[winner].TargetUsable < o.Observed {
		addReason(&o.Warnings, "partial_usable_coverage")
	}
	if q.Period == "latest" {
		addReason(&o.Reasons, "latest_observed_period")
	}
	if len(eligible) == 1 {
		addReason(&o.Reasons, "only_eligible_source")
	}
	addReason(&o.Reasons, "covers_all_usable_target_keys")
	return o, nil
}

func (o *SourceSelection) compareSources(x, y selectionSource, target map[string]bool) *Freshness {
	// Evaluate the actual fields even when a dataset has several measures
	// with the same ID. Other columns must not hide a method conflict.
	x.source.Measures = []Measure{x.measure}
	y.source.Measures = []Measure{y.measure}
	a, b := mark(x.source), mark(y.source)
	docs := matchDocs(a.doc, b.doc)
	f := freshness(a.doc, b.doc, docs)
	m := alignment(o.Request.Measurement, a, b)
	p := SelectionComparison{Left: x.source.ID, Right: y.source.ID, Freshness: f, Method: m.Method.Status, Units: compareUnits(x.measure.Unit, y.measure.Unit)}
	if docs != nil {
		p.Relation = docs.Link
		p.Documentation = docs.Status
	}
	if f != nil {
		switch f.Downstream {
		case "left":
			p.ReferenceField = docs.LeftField
		case "right":
			p.ReferenceField = docs.RightField
		}
		switch f.Reason {
		case "future_timestamp", "invalid_clock":
			addReason(&o.Reasons, "invalid_publisher_clock")
		case "reference_on_other_resource", "missing_or_conflicting_metadata", "different_metadata_days", "no_unambiguous_data_clock":
			addReason(&o.Reasons, "unverified_resource_link")
		}
		if f.Status == "unknown" {
			addReason(&o.Warnings, "uncertain_publisher_dates")
		}
		if f.DistributionKind == "upstream_api" {
			addReason(&o.Warnings, "download_may_differ_from_datastore")
		}
	}
	if p.Units.Canonical == "" {
		addReason(&o.Reasons, "incompatible_units")
	}
	col := columnDocs(a.doc, b.doc, x.measure.Field, y.measure.Field)
	if p.Method == "conflicting_hints" || p.Method == "different_contract" || p.Documentation == "conflicting_hints" || col != nil && col.Status == "conflicting_hints" {
		addReason(&o.Reasons, "conflicting_methods")
	} else if p.Method != "same_contract" {
		addReason(&o.Warnings, "method_not_verified")
	}
	for k, v := range x.values.cells {
		w := y.values.cells[k]
		if p.Units.Canonical == "" || v == "" || w == "" {
			continue
		}
		p.Compared++
		if v != w {
			p.Different++
		}
		if target[k] {
			p.TargetCompared++
			if v != w {
				p.TargetDifferent++
			}
		}
	}
	if p.Compared == 0 {
		addReason(&o.Reasons, "no_usable_overlap")
	} else if p.Compared == p.Different {
		addReason(&o.Reasons, "no_agreeing_observations")
	}
	if p.TargetDifferent != 0 {
		addReason(&o.Reasons, "conflicting_target_values")
	}
	if p.Different > p.TargetDifferent {
		addReason(&o.Warnings, "differences_outside_target")
	}
	o.Comparisons = append(o.Comparisons, p)
	return f
}
