package indicators

import (
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

type policyRow struct{ year, city, sector, value, flag string }

// Each panel starts with one shared historical observation. Use the same
// numeric and quality parsing as a saved page, including real zero values.
func policyPanel(t *testing.T, id string, extra ...policyRow) selectionSource {
	t.Helper()
	rows := append([]policyRow{{"2023", "08101", "services", "100", ""}}, extra...)
	return policyRows(t, id, rows...)
}

func policyRows(t *testing.T, id string, rows ...policyRow) selectionSource {
	t.Helper()
	const day = "2026-03-15"
	const region = "analisi.transparenciacatalunya.cat"
	m := Measure{ID: "energy", Field: "consum", Role: "measurement", Unit: "kWh"}
	s := SemanticSource{
		Reference:     Reference{ID: id, Date: day, Dataset: "8idm-becu", Portal: region, Publisher: "Generalitat de Catalunya"},
		Documentation: &SourceDocumentation{Date: day, Status: "no_hints"},
		Measures:      []Measure{m},
	}
	rev := sourcedir.Revision{Kind: "data", Field: "resource.data_updated_at", Value: "2026-03-01T10:00:00Z"}
	if id != "region" {
		s.Portal, s.Dataset, s.Publisher = "dadesobertes.example.org", id, "Ajuntament"
		s.Documentation.Upstream = []sourcedir.DatasetLink{{Field: "resources[0].original_url", Host: region, ID: "8idm-becu"}}
		rev = sourcedir.Revision{Kind: "resource", ResourceID: "r", Field: "resources[0].last_modified", Value: "2026-03-05T10:00:00Z"}
	}
	s.Edition = edition(sourcedir.Row{Resources: 1, Revisions: []sourcedir.Revision{rev}}, "")
	v := newValueIndex(m.Field)
	v.Pages = []portals.Source{{AccessDate: day}}
	keys := []ValueKey{{Left: "year"}, {Left: "city"}, {Left: "sector"}}
	for _, r := range rows {
		row := map[string]any{"year": r.year, "city": r.city, "sector": r.sector, m.Field: r.value, "note": r.flag}
		if err := v.add(row, m, ValueSide{Flags: []string{"note"}}, keys, true, nil); err != nil {
			t.Fatal(err)
		}
	}
	return selectionSource{source: s, measure: m, values: v}
}

func runPolicy(t *testing.T, period string, minimum int, src ...selectionSource) SourceSelection {
	t.Helper()
	q := SelectionQuery{Measurement: "energy", Period: period, Minimum: minimum}
	for _, s := range src {
		side := ValueSide{IDs: []string{"page-" + s.source.ID}, Field: s.measure.Field, Flags: []string{"note"}}
		q.Candidates = append(q.Candidates, SelectionInput{ID: s.source.ID, ValueSide: side})
	}
	got, err := evaluateSources(t.Context(), q, selectionAxis{year: 0, month: -1, scope: []int{1}}, src)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != len(src) || len(got.Comparisons) != len(src)*(len(src)-1)/2 {
		t.Fatalf("incomplete audit: %+v", got)
	}
	return got
}

func requirePolicyReview(t *testing.T, got SourceSelection, reason string) {
	t.Helper()
	if got.Status != "review_required" || got.SelectedID != "" || !slices.Contains(got.Reasons, reason) {
		t.Fatalf("expected review for %q, got %+v", reason, got)
	}
}

func TestSelectionPolicyObservationPeriod(t *testing.T) {
	original := policyPanel(t, "region", policyRow{"2024", "08101", "services", "12", ""}, policyRow{"2025", "08101", "services", "0", ""})
	local := policyPanel(t, "city", policyRow{"2024", "08101", "services", "11", ""})
	for _, sources := range [][]selectionSource{{original, local}, {local, original}} {
		got := runPolicy(t, "latest", 100, sources...)
		if got.Status != "selected" || got.SelectedID != "region" || got.Target != "2025" || got.Observed != 1 || !slices.Contains(got.Warnings, "differences_outside_target") {
			t.Fatalf("latest observation should outrank the mirror's newer publisher clock: %+v", got)
		}
		c := got.Comparisons[0]
		if c.Compared != 2 || c.Different != 1 || c.TargetCompared != 0 || c.TargetDifferent != 0 || c.Freshness == nil || c.Freshness.Status != "downstream_newer" || c.ReferenceField != "resources[0].original_url" {
			t.Fatalf("wrong comparison scope: %+v", c)
		}
		for _, r := range got.Rows {
			if r.ID == "region" && (r.Role != "upstream" || !r.Eligible || r.TargetUsable != 1 || r.LastUsable != "2025" || r.Window.Only != 1) ||
				r.ID == "city" && (r.Role != "republisher" || r.Eligible || r.TargetAbsent != 1 || r.TargetExcluded != 0) {
				t.Fatalf("wrong source diagnostics: %+v", r)
			}
		}
	}
	for _, period := range []string{"2024", "all"} {
		got := runPolicy(t, period, 1, original, local)
		requirePolicyReview(t, got, "conflicting_target_values")
		if got.Comparisons[0].TargetDifferent != 1 {
			t.Fatal(got.Comparisons)
		}
	}
	requirePolicyReview(t, runPolicy(t, "2022", 1, original, local), "period_not_observed")
}

func TestSelectionPolicyCoverageAndFlags(t *testing.T) {
	original := policyPanel(t, "region",
		policyRow{"2025", "08101", "services", "0", ""},
		policyRow{"2025", "08101", "industry", "17", ""},
		policyRow{"2025", "08101", "homes", "0", "suppressed"})
	local := policyPanel(t, "city")
	requirePolicyReview(t, runPolicy(t, "latest", 67, local, original), "no_candidate_covers_target")
	got := runPolicy(t, "latest", 66, local, original)
	r := got.Rows[1]
	if got.SelectedID != "region" || got.Observed != 3 || r.TargetExcluded != 1 || r.TargetUsable != 2 || r.Window.Flagged != 1 || r.TargetFlagged != 1 || !slices.Contains(got.Warnings, "partial_usable_coverage") {
		t.Fatalf("expected 2/3 usable, including a real zero: %+v", got)
	}
	// A republisher cannot bypass an explicit upstream suppression by
	// dropping a quality field and reporting a numeric placeholder.
	unflagged := policyPanel(t, "city",
		policyRow{"2025", "08101", "services", "0", ""},
		policyRow{"2025", "08101", "industry", "17", ""},
		policyRow{"2025", "08101", "homes", "0", ""})
	got = runPolicy(t, "latest", 100, original, unflagged)
	requirePolicyReview(t, got, "no_candidate_covers_target")
	if !slices.Contains(got.Rows[1].Issues, "upstream_flagged") {
		t.Fatal(got.Rows[1])
	}
	invalid := policyPanel(t, "region", policyRow{"2025", "08101", "homes", "", ""}, policyRow{"2025", "08101", "services", "?", ""})
	got = runPolicy(t, "latest", 1, invalid, local)
	requirePolicyReview(t, got, "no_usable_target")
	if got.Target != "2025" || got.Rows[0].LastUsable != "2023" || got.Rows[0].Window.Invalid != 1 || got.Rows[0].Window.Missing != 1 {
		t.Fatalf("unexpected fallback or missing data accounting: %+v", got)
	}
}

func TestSelectionPolicyTiesAndLineage(t *testing.T) {
	original := policyPanel(t, "region")
	recent := policyRow{"2025", "08101", "services", "20", ""}
	a, b := policyPanel(t, "first", recent), policyPanel(t, "second", recent)
	got := runPolicy(t, "2023", 100, a, original, b)
	if got.SelectedID != "region" || !slices.Contains(got.Reasons, "upstream_preferred_on_equal_coverage") {
		t.Fatalf("two copies should not outvote their source: %+v", got)
	}
	got = runPolicy(t, "latest", 100, original, a)
	if got.SelectedID != "first" || !slices.Contains(got.Warnings, "republisher_selected") {
		t.Fatalf("expected only complete copy: %+v", got)
	}
	requirePolicyReview(t, runPolicy(t, "latest", 100, a, b), "no_common_upstream")
	requirePolicyReview(t, runPolicy(t, "latest", 100, b, original, a), "indistinguishable_copies")
	original.source.Documentation.Upstream = []sourcedir.DatasetLink{{Field: "url", Host: a.source.Portal, ID: a.source.Dataset}}
	requirePolicyReview(t, runPolicy(t, "latest", 100, a, original), "circular_reference")
}

func TestSelectionPolicyComplementaryGaps(t *testing.T) {
	a := policyPanel(t, "region", policyRow{"2025", "08101", "homes", "8", ""})
	b := policyPanel(t, "city", policyRow{"2025", "08101", "services", "9", ""})
	got := runPolicy(t, "latest", 50, a, b)
	requirePolicyReview(t, got, "no_candidate_covers_target")
	for _, r := range got.Rows {
		if got.Observed != 2 || r.TargetUsable != 1 || r.TargetAbsent != 1 || !slices.Contains(r.Issues, "missing_usable_keys") {
			t.Fatalf("complementary missing keys must not be silently merged: %+v", got)
		}
	}
}

func TestSelectionPolicyKeyGuards(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		row          policyRow
	}{
		{"future year", "future_observations", policyRow{"2027", "08101", "services", "18", ""}},
		{"different scopes", "different_scope", policyRow{"2023", "08019", "services", "18", ""}},
		{"bad year", "invalid_period_keys", policyRow{"202x", "08101", "services", "18", ""}},
		{"duplicate", "ambiguous_keys", policyRow{"2023", "08101", "services", "100", ""}},
		{"unkeyed", "ambiguous_keys", policyRow{"2023", "", "services", "18", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := policyPanel(t, "region"), policyPanel(t, "city", tc.row)
			requirePolicyReview(t, runPolicy(t, "latest", 1, a, b), tc.reason)
		})
	}
}

func TestSelectionPolicyGuards(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*selectionSource, *selectionSource)
	}{
		{"missing publisher", "unverified_publisher", func(a, b *selectionSource) { a.source.Publisher = "" }},
		{"wrong host", "no_common_upstream", func(a, b *selectionSource) { b.source.Documentation.Upstream[0].Host = "other.example.org" }},
		{"other resource", "unverified_resource_link", func(a, b *selectionSource) { b.source.Documentation.Upstream[0].Field = "resources[1].original_url" }},
		{"metadata only", "unverified_resource_link", func(a, b *selectionSource) { a.source.Edition.Data = nil }},
		{"different metadata days", "unverified_resource_link", func(a, b *selectionSource) { b.source.Documentation.Date = "2026-03-14" }},
		{"different sample days", "different_access_days", func(a, b *selectionSource) { b.values.Pages[0].AccessDate = "2026-03-14" }},
		{"missing sample day", "missing_access_day", func(a, b *selectionSource) { b.values.Pages[0].AccessDate = "" }},
		{"future revision", "invalid_publisher_clock", func(a, b *selectionSource) { b.source.Edition.Data.Value = "2026-03-20T01:00:00Z" }},
		{"invalid revision", "invalid_publisher_clock", func(a, b *selectionSource) { a.source.Edition.Data.Value = "2026-02-29" }},
		{"missing start", "partial_query", func(a, b *selectionSource) { a.values.Offset = 500 }},
		{"missing end", "partial_query", func(a, b *selectionSource) { b.values.More = true }},
		{"units", "incompatible_units", func(a, b *selectionSource) { b.measure.Unit = "count" }},
		{"column methods", "conflicting_methods", func(a, b *selectionSource) {
			a.source.Documentation.Columns = map[string][]DocHint{"consum": {{Axis: "operation", Value: "mean"}}}
			b.source.Documentation.Columns = map[string][]DocHint{"consum": {{Axis: "operation", Value: "maximum"}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := policyPanel(t, "region"), policyPanel(t, "city")
			tc.change(&a, &b)
			requirePolicyReview(t, runPolicy(t, "latest", 1, a, b), tc.reason)
		})
	}
}

func TestSelectionPolicyUncertainClock(t *testing.T) {
	a, b := policyPanel(t, "region"), policyPanel(t, "city")
	b.source.Edition.Data.Value = "2026-03-01"
	got := runPolicy(t, "latest", 100, b, a)
	f := got.Comparisons[0].Freshness
	if got.SelectedID != "region" || f == nil || f.Status != "unknown" || f.Reason != "overlapping_clock_ranges" || !slices.Contains(got.Warnings, "uncertain_publisher_dates") || !slices.Contains(got.Warnings, "method_not_verified") {
		t.Fatalf("do not infer clock order or method equality: %+v", got)
	}
}

func TestSelectionPolicySelectedFieldMethod(t *testing.T) {
	a, b := policyPanel(t, "region"), policyPanel(t, "city")
	// The catalog offers both the raw field and another measurement of
	// the same family. Only the operator's selected fields should match.
	a.measure.Field, b.measure.Field = "energy_mean", "energy_max"
	for _, s := range []*selectionSource{&a, &b} {
		s.source.Measures = append(s.source.Measures, s.measure)
		s.values.Field = s.measure.Field
	}
	got := runPolicy(t, "latest", 100, a, b)
	requirePolicyReview(t, got, "conflicting_methods")
	if c := got.Comparisons[0]; c.Method != "conflicting_hints" || c.TargetCompared != 1 || c.TargetDifferent != 0 {
		t.Fatalf("matching numbers cannot reconcile mean and maximum: %+v", c)
	}
}

func TestSelectionPolicyNeedsHistoricalAgreement(t *testing.T) {
	a := policyPanel(t, "region", policyRow{"2025", "08101", "services", "18", ""})
	b := policyRows(t, "city", policyRow{"2023", "08101", "services", "101", ""})
	got := runPolicy(t, "latest", 100, a, b)
	requirePolicyReview(t, got, "no_agreeing_observations")
	if c := got.Comparisons[0]; c.Compared != 1 || c.Different != 1 || c.TargetDifferent != 0 {
		t.Fatal(c)
	}
	b = policyRows(t, "city", policyRow{"2023", "08101", "services", "101", "suppressed"})
	requirePolicyReview(t, runPolicy(t, "latest", 100, a, b), "no_usable_overlap")
}

func TestSelectionPolicyTargetMustCoverEachScope(t *testing.T) {
	a := policyPanel(t, "region", policyRow{"2024", "08019", "services", "4", ""}, policyRow{"2025", "08101", "services", "1", ""})
	b := policyPanel(t, "city", policyRow{"2024", "08019", "services", "4", ""})
	got := runPolicy(t, "latest", 1, a, b)
	requirePolicyReview(t, got, "no_candidate_covers_target")
	if got.Observed != 1 || got.Rows[0].TargetUsable != 1 || !slices.Contains(got.Rows[0].Issues, "incomplete_target_scope") {
		t.Fatalf("all observed target keys can still omit a city: %+v", got)
	}
}
