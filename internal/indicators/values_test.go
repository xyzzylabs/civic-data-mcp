package indicators

import (
	"encoding/json"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestExactExpandedValues(t *testing.T) {
	// All keys, including unusable ones, must contribute to overlap.
	a, b := newValueIndex("t"), newValueIndex("t")
	add := func(v *valueIndex, key, x, note any) {
		t.Helper()
		unit, dec := "°C", "comma"
		if v == b {
			unit, dec = "°F", "dot"
		}
		row := map[string]any{"t": x, "k": key, "notes": note}
		err := v.add(row, Measure{Field: "t", Unit: unit}, ValueSide{Decimal: dec, Flags: []string{"notes"}}, []ValueKey{{Left: "k", Right: "k"}}, v == a, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func() *ValueCheck { return checkValues(a, b, compareUnits("°C", "°F")) }
	add(a, "a", "0,0", nil)
	if check().Status != "no_common_keys" {
		t.Fatal(check())
	}
	add(b, "a", json.Number("32"), nil)
	if v := check(); v.Status != "equal_in_samples" || v.Equal != 1 || v.Units.Canonical != "degC" {
		t.Fatal(v)
	}
	a.More = true
	if check().Status != "equal_on_subset" {
		t.Fatal(check())
	}
	a.More = false
	b.Offset = 1
	if check().Status != "equal_on_subset" {
		t.Fatal(check())
	}
	b.Offset = 0
	add(a, "a", 1, nil)
	add(a, "a", "0", nil)
	if v := check(); v.Status != "no_usable_values" || v.Left.Duplicates != 1 {
		t.Fatal(v)
	}
	for _, k := range []string{"x", "y", "z", "w", "n", "r"} {
		add(b, k, "32", nil)
	}
	add(a, "x", nil, nil)
	add(a, "y", "", nil)
	add(a, "z", "0", "suppressed")
	add(a, "w", "-", "")
	add(a, "n", "0,001", "")
	add(a, "r", json.Number("0.0"), "")
	add(a, "01", "0", nil)
	add(b, "1", "0", nil)
	add(b, " ", "0", nil)
	v := check()
	if v.Status != "differences" || v.Common != 7 || v.Compared != 2 || v.Different != 1 || v.Equal != 1 || v.Excluded != 5 || v.Left.Missing != 2 || v.Left.Flagged != 1 || v.Left.Invalid != 2 || v.Right.NoKey != 1 || v.Left.Only != 1 || v.Right.Only != 1 {
		t.Fatalf("%+v", v)
	}
}

func TestExpandedNumbers(t *testing.T) {
	for _, tc := range []struct {
		raw       any
		dec, want string
	}{
		{"9007199254740993", "", "9007199254740993"}, {"1.25", "dot", "5/4"}, {"1,25", "comma", "5/4"},
		{json.Number("1.25"), "comma", "5/4"}, {"1,200", "", ""}, {"1.200", "", ""}, {"1.200,01", "comma", ""},
		{"1,200.01", "dot", ""}, {"10.1", "comma", ""}, {"10,1", "dot", ""}, {"*", "dot", ""}, {false, "", ""},
	} {
		v := newValueIndex("m")
		got := v.readNumber(map[string]any{"m": tc.raw}, Measure{Field: "m", Unit: "kg"}, ValueSide{Decimal: tc.dec})
		if got != tc.want || (got == "" && v.Invalid != 1) {
			t.Fatalf("%v %q => %q", tc.raw, tc.dec, got)
		}
	}
}

func TestValuePageGuards(t *testing.T) {
	fields := []string{"year", "v"}
	p := func(offset int) portals.Result {
		return portals.Result{Portal: "aoc", Mode: "ckan_datastore", Request: portals.Request{DatasetID: "d", ResourceID: "a", Limit: 1, Offset: offset, Columns: fields},
			Datasets: []portals.Dataset{{Fields: []portals.Field{{Name: "year"}, {Name: "v"}}}},
			Rows:     []map[string]any{{"year": "2020", "v": "0"}}, More: true, Sources: []portals.Source{{SHA256: "pin"}, {AccessDate: "2024-01-05"}}}
	}
	base, prev := p(0), p(0)
	if err := validateValuePage(base, p(1), fields, &prev); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*portals.Result){
		func(x *portals.Result) { x.Request.Offset++ },
		func(x *portals.Result) { x.Request.DatasetID = "b" },
		func(x *portals.Result) { x.Request.ResourceID = "b" },
		func(x *portals.Result) { x.Sources[0].SHA256 = "other" },
		func(x *portals.Result) { x.Sources[1].AccessDate = "2024-01-06" },
		func(x *portals.Result) { x.Request.Columns = fields[:1] },
		func(x *portals.Result) { x.Request.Filters = map[string]string{"year": "2020"} },
	} {
		x := p(1)
		mutate(&x)
		if validateValuePage(base, x, fields, &prev) == nil {
			t.Fatal("mixed pages")
		}
	}
	prev.More = false
	if validateValuePage(base, p(1), fields, &prev) == nil || validateValuePage(base, p(1), []string{"x"}, nil) == nil {
		t.Fatal("unexpected page")
	}
}

func TestValueSelection(t *testing.T) {
	s := SemanticSource{Measures: []Measure{{Role: "measurement", ID: "energy", Field: "v", Unit: "kWh"}, {Role: "measurement", ID: "energy", Field: "v2", Unit: "kWh"}}}
	side := ValueSide{IDs: []string{"id"}}
	if _, err := valueMeasure(s, "energy", side); err == nil {
		t.Fatal("ambiguous measure")
	}
	side.Field = "v"
	m, err := valueMeasure(s, "energy", side)
	if err != nil || m.Field != "v" {
		t.Fatal(err)
	}
	for _, keys := range [][]ValueKey{nil, {{Left: "v"}}, {{Left: "year"}, {Left: "year"}}, {{Left: "city", Municipality: true}}} {
		if _, err := validateValueFields(m, side, keys, true, nil); err == nil {
			t.Fatal(keys)
		}
	}
	side.Flags = []string{"v"}
	if _, err := validateValueFields(m, side, []ValueKey{{Left: "date"}}, true, nil); err == nil {
		t.Fatal("flag is value field")
	}
	if _, err := library(nil).audit(t.Context(), t.TempDir(), AuditQuery{Values: &ValueRequest{}}); err == nil {
		t.Fatal("missing explicit pair")
	}
}
