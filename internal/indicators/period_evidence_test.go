package indicators

import (
	"encoding/json"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestExplicitIntegerCounts(t *testing.T) {
	for _, tc := range []struct {
		raw            any
		grouping, want string
	}{
		{"1.023", "dot", "1023"}, {"1.123.456", "dot", "1123456"}, {"0", "dot", "0"},
		{"1,023", "comma", "1023"}, {"1,023", "dot", ""}, {"1234", "comma", "1234"},
		{json.Number("1.023"), "dot", ""}, {json.Number("1023"), "dot", "1023"},
		{"1.023", "", ""}, {"0.123", "dot", ""}, {"-1", "dot", ""}, {"1.2", "dot", ""},
		{"1.000,00", "dot", ""}, {"2e3", "dot", ""}, {"1234.567", "dot", ""},
	} {
		v := newValueIndex("v")
		n := v.readNumber(map[string]any{"v": tc.raw}, Measure{Field: "v", Unit: "count"}, ValueSide{counts: true, IntegerGrouping: tc.grouping})
		if n != tc.want || (n == "" && v.Invalid != 1) {
			t.Fatalf("%v %s: %q", tc.raw, tc.grouping, n)
		}
	}
	m := Measure{Field: "v", ID: "reported_incidents", Role: "measurement"}
	side := ValueSide{counts: true}
	if got, err := valueMeasure(SemanticSource{Measures: []Measure{m}}, m.ID, side); err != nil || got.Unit != "count" {
		t.Fatal(got, err)
	}
	for _, bad := range []Measure{{Field: "v", ID: "power", Role: "measurement"}, {Field: "v", ID: "reported_incidents", Unit: "kg", Role: "measurement"}} {
		if _, err := valueMeasure(SemanticSource{Measures: []Measure{bad}}, bad.ID, side); err == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []ValueSide{{IntegerGrouping: "dot"}, {counts: true, Decimal: "comma"}, {counts: true, IntegerGrouping: "space"}} {
		if _, err := seriesColumns(m, bad, []ValueKey{{Left: "k"}}, true, nil); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestPeriodEndCoverage(t *testing.T) {
	mk := func() *valueIndex {
		v := newValueIndex("v")
		v.Pages = []portals.Source{{AccessDate: "2026-12-25"}}
		v.cells[`["2026","9"]`] = "1"
		return v
	}
	keys := []ValueKey{{Period: "year"}, {Period: "month"}}
	link := &Freshness{Downstream: "left"}
	a, b := mk(), mk()
	b.cells[`["2026","10"]`] = "0"
	b.cells[`["2026","11"]`] = ""
	e, err := comparePeriods(a, b, keys, link)
	if err != nil || e.Status != "downstream_coverage_lag" || e.Left.Last != "2026-09" || e.Right.Last != "2026-11" || e.Right.Later != 2 || e.Right.Keys != 2 || e.Right.Usable != 1 {
		t.Fatal(e, err)
	}
	if e, err = comparePeriods(b, a, keys, &Freshness{Downstream: "right"}); err != nil || e.Status != "downstream_coverage_lag" {
		t.Fatal(e, err)
	}
	if e, err = comparePeriods(b, a, keys, link); err != nil || e.Status != "downstream_extends_further" {
		t.Fatal(e, err)
	}
	if e, err = comparePeriods(b, b, keys, link); err != nil || e.Status != "same_period_end" {
		t.Fatal(e, err)
	}
	if e, err = comparePeriods(a, b, keys, nil); err != nil || e.Reason != "unverified_link" {
		t.Fatal(e, err)
	}
	for _, change := range []func(*valueIndex){
		func(v *valueIndex) { v.More = true }, func(v *valueIndex) { v.Offset = 1 }, func(v *valueIndex) { v.Duplicates = 1 },
		func(v *valueIndex) { v.NoKey = 1 }, func(v *valueIndex) { v.Pages[0].AccessDate = "2026-12-24" },
		func(v *valueIndex) { v.cells[`["2026","13"]`] = "1" }, func(v *valueIndex) { v.cells[`["2026","10"]`] = "" },
		func(v *valueIndex) { v.cells[`["2026","9"]`] = "" }, func(v *valueIndex) { delete(v.cells, `["2026","9"]`) },
	} {
		v := mk()
		v.cells[`["2026","10"]`] = "0"
		change(v)
		if e, err := comparePeriods(a, v, keys, link); err != nil || e.Status != "unknown" || e.Reason == "" {
			t.Fatal(e, err)
		}
	}
	if e, err = comparePeriods(a, b, []ValueKey{{}}, link); err != nil || e != nil {
		t.Fatal(e, err)
	}
	for _, bad := range [][]ValueKey{
		{{Period: "month"}}, {{Period: "year"}, {Period: "year"}}, {{Period: "year", Municipality: true}},
		{{Period: "year", MonthEnds: map[string]int{"Q2": 6}}}, {{Period: "year"}, {Period: "month", MonthEnds: map[string]int{"Q2": 13}}},
	} {
		if _, err := comparePeriods(a, b, bad, link); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestOverlappingPeriodLabels(t *testing.T) {
	a, b := newValueIndex("contracts"), newValueIndex("contracts")
	for _, v := range []*valueIndex{a, b} {
		v.Pages = []portals.Source{{AccessDate: "2026-12-25"}}
		v.cells[`["2026","gener-març"]`] = "30"
	}
	b.cells[`["2026","abril-juny"]`] = "37"
	b.cells[`["2026","gener-juny"]`] = "67"
	keys := []ValueKey{{Period: "year"}, {Period: "month", MonthEnds: map[string]int{"gener-març": 3, "abril-juny": 6, "gener-juny": 6}}}
	e, err := comparePeriods(a, b, keys, &Freshness{Downstream: "left"})
	if err != nil || e.Status != "downstream_coverage_lag" || e.Right.Later != 1 || e.Right.Keys != 2 || e.Right.Last != "2026-06" {
		t.Fatal(e, err)
	}
	delete(keys[1].MonthEnds, "abril-juny")
	e, err = comparePeriods(a, b, keys, &Freshness{Downstream: "left"})
	if err != nil || e.Status != "unknown" || e.Right.Invalid != 1 {
		t.Fatal(e, err)
	}
}
