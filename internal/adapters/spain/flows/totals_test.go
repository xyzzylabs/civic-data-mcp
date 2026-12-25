package flows

import (
	"math"
	"testing"
)

func TestReportedTotalsFollowSelectionNotPage(t *testing.T) {
	for _, partial := range []bool{false, true} {
		dir, manifest, _ := fixture(t, partial, nil)
		root := t.TempDir()
		first, err := Import(t.Context(), root, manifest, dir)
		if err != nil {
			t.Fatal(err)
		}
		q := first.Evidence.Query
		q.Origin = "0801901"
		q.Destination = "0801902"
		for _, check := range []struct {
			period string
			offset int
			want   *ReportedTotals
		}{
			{"", 0, &ReportedTotals{"1.101", "2.102"}},
			{"", 22, &ReportedTotals{"1.101", "2.102"}},
			{"00", 0, &ReportedTotals{"1.101", "2.102"}},
			{"01", 0, &ReportedTotals{"0.000", "0.000"}},
			{"02", 0, nil},
		} {
			q.Period, q.Offset = check.period, check.offset
			r, err := Read(t.Context(), root, q)
			if err != nil {
				t.Fatal(err)
			}
			if partial || check.want == nil {
				if r.Reported != nil {
					t.Fatalf("unexpected totals for %v partial=%v", q, partial)
				}
			} else if r.Reported == nil || *r.Reported != *check.want {
				t.Fatalf("%v: got %v, want %v", q, r.Reported, check.want)
			}
		}
		q.Period = ""
		q.Destination = "0801903"
		r, err := Read(t.Context(), root, q)
		if err != nil || r.Reported != nil || r.Selection.Excluded != 24 {
			t.Fatalf("excluded: %v %v", r.Selection, err)
		}
	}
}

func TestMeasureBudgetAndCanonicalPrecision(t *testing.T) {
	var total int64
	if !addMeasure(&total, "200000000.001") || !addMeasure(&total, "0.009") || decimal(total) != "200000000.010" {
		t.Fatal(total)
	}
	for _, value := range []string{"1", "1.1", "1.1234", "1.00x", ".001", "+1.000", "-0.123", "01.000", "9223372036854775.808"} {
		if addMeasure(&total, value) {
			t.Fatal(value)
		}
	}
	total = math.MaxInt64
	if addMeasure(&total, "0.001") || total != math.MaxInt64 {
		t.Fatal("overflow accepted")
	}
}
