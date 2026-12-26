package indicators

import (
	"slices"
	"testing"
)

func TestEducationYearSelection(t *testing.T) {
	for _, id := range []string{"public_school_teachers", "subsidized_eso_students"} {
		q := selectionRequest()
		q.Measurement, q.Period = id, "2024"
		if _, err := q.validate(); err == nil {
			t.Fatal("accepted a monthly key for an academic year")
		}
		q.Keys = q.Keys[:2]
		axis, err := q.validate()
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range []string{`["Vila","2024/2025"]`, `["Vila","2024-2025"]`} {
			p, scope, ok := axis.decode(raw)
			if !ok || p != "2024" || scope != `["Vila"]` {
				t.Fatal(raw, p, scope, ok)
			}
		}
		for _, raw := range []string{`["Vila"]`, `["Vila","2024"]`, `["Vila","2024/25"]`,
			`["Vila","0000/0001"]`, `["Vila","2024 +2025"]`, `["Vila","2024 2025"]`,
			`["Vila","2024-2024"]`, `["Vila","2024/2026"]`, `["Vila","2024/2025 "]`} {
			if _, _, ok := axis.decode(raw); ok {
				t.Fatal("accepted malformed school year", raw)
			}
		}
	}

	q := selectionRequest()
	q.Measurement = "school_enrollment"
	q.Keys = q.Keys[:2]
	axis, err := q.validate()
	if err != nil {
		t.Fatal(err)
	}
	if p, _, ok := axis.decode(`["Vila","2024"]`); !ok || p != "2024" {
		t.Fatal("lost published start year", p)
	}
	if _, _, ok := axis.decode(`["Vila","2024/2025"]`); ok {
		t.Fatal("enrollment requires the published numeric year")
	}
}

func TestEducationExactKeys(t *testing.T) {
	q := SelectionQuery{Measurement: "public_school_teachers", Period: "latest", Minimum: 100, Candidates: make([]SelectionInput, 2)}
	axis := selectionAxis{year: 0, month: -1, scope: []int{1}, schoolYear: true}
	row := policyRow{"2024/2025", "Vila", "School A", "33", ""}
	for _, other := range []policyRow{
		{"2024-2025", "Vila", "School A", "33", ""},
		{"2024/2025", "Vila", "School B", "33", ""},
	} {
		src := []selectionSource{policyRows(t, "copy", row), policyRows(t, "region", other)}
		got, err := evaluateSources(t.Context(), q, axis, src)
		if err != nil || got.Target != "2024" || got.Observed != 2 || got.SelectedID != "" || !slices.Contains(got.Reasons, "no_usable_overlap") {
			t.Fatalf("mismatched keys %v %v", got.Reasons, err)
		}
	}
	src := []selectionSource{policyRows(t, "copy", row, row), policyRows(t, "region", row)}
	got, err := evaluateSources(t.Context(), q, axis, src)
	if err != nil || got.SelectedID != "" || !slices.Contains(got.Reasons, "ambiguous_keys") {
		t.Fatalf("duplicate school key %v %v", got.Reasons, err)
	}
}
