package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const sample = `{"id":"a","measure":"alpha","scope":"s","grain":"day","unit":"mm","start":1,"end":10,"access":"fragment"}`

func input(needs string, records ...string) string {
	return fmt.Sprintf(`{"schema":"coverage_query/v1","needs":[%s],"scope":"s","grain":"day","unit":"mm","start":1,"end":10,"records":[%s]}`, needs, strings.Join(records, ","))
}

func output(t *testing.T, raw string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(nil, strings.NewReader(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestCoverageAndOrder(t *testing.T) {
	const metadata = `{"id":"b","measure":"alpha","scope":"t","grain":"week","unit":"cm","start":2,"end":9,"access":"metadata"}`
	const hidden = `{"id":"d","measure":"beta","scope":"s","grain":"day","unit":"mm","start":1,"end":10,"access":"denied"}`
	const other = `{"id":"c","measure":"gamma","scope":"s","grain":"day","unit":"mm","start":1,"end":10,"access":"fragment"}`
	want := `{"schema":"measurement_coverage/v1","items":[{"measure":"alpha","hits":[{"id":"a","gaps":[]},{"id":"b","gaps":["access","scope","grain","unit","period"]}]},{"measure":"beta","hits":[]}]}` + "\n"
	for _, raw := range []string{
		input(`"beta","alpha"`, metadata, other, hidden, sample),
		input(`"alpha","beta"`, sample, hidden, other, metadata),
	} {
		if got := output(t, raw); got != want {
			t.Fatalf("unexpected page: %s", got)
		}
	}
	if got := output(t, input(`"alpha"`)); got != `{"schema":"measurement_coverage/v1","items":[{"measure":"alpha","hits":[]}]}`+"\n" {
		t.Fatal(got)
	}
}

func TestInclusivePeriods(t *testing.T) {
	want := dimensions{"s", "day", "mm", 1, 10}
	for _, tc := range []struct {
		start, end int64
		access     string
		gaps       []string
	}{
		{0, 1_000_000_000, "fragment", nil},
		{1, 10, "metadata", []string{"access"}},
		{1, 5, "fragment", []string{"period"}},
		{6, 10, "fragment", []string{"period"}},
		{10, 10, "fragment", []string{"period"}},
		{11, 12, "metadata", []string{"access", "period"}},
	} {
		r := record{dimensions: want, access: tc.access}
		r.start, r.end = tc.start, tc.end
		if got := gaps(want, r); !slices.Equal(got, tc.gaps) {
			t.Fatalf("%+v: %v", tc, got)
		}
	}
	single := strings.ReplaceAll(input(`"alpha"`, sample), `"end":10`, `"end":1`)
	if !strings.Contains(output(t, single), `"gaps":[]`) {
		t.Fatal("one inclusive time point should be covered")
	}
}

func refuse(t *testing.T, raw string, args ...string) {
	t.Helper()
	var out bytes.Buffer
	if run(args, strings.NewReader(raw), &out) == nil || out.Len() != 0 {
		t.Fatal("invalid input must fail without a result")
	}
}

func TestRefusals(t *testing.T) {
	in := input(`"alpha"`, sample)
	refuse(t, in, "unexpected")
	for _, bad := range []string{"", "[]", "null", "{}", in + " {}", in + " null", in[:len(in)-1], in + "\xff",
		input("", sample), input(`"alpha","alpha"`), input(`"alpha"`, sample, sample), input(`"alpha"`, "null")} {
		refuse(t, bad)
	}
	for from, replacements := range map[string][]string{
		`"schema":"coverage_query/v1",`: {"", `"schema":"coverage_query/v2",`, `"schema":"coverage_query/v1","extra":0,`},
		`"needs"`:                       {`"Needs"`, `"needs":[],"ne\u0065ds"`},
		`["alpha"]`:                     {"null", "[null]", `["0a"]`, `["a.b"]`, `["` + strings.Repeat("a", 49) + `"]`},
		`[` + sample + `]`:              {"null", "{}"},
		`"id":"a",`:                     {"", `"ID":"a",`, `"id":"a","id":"a",`, `"id":null,`},
		`"measure":"alpha"`:             {`"measure":null`, `"measure":"A"`, `"measure":"other","extra":0`},
		`"access":"fragment"`:           {`"access":"public"`, `"access":null`, `"access":"Fragment"`},
	} {
		for _, replacement := range replacements {
			refuse(t, strings.Replace(in, from, replacement, 1))
		}
	}
	for from, replacements := range map[string][]string{
		`"start":1,`:  {"", `"start":-1,`, `"start":11,`, `"start":true,`, `"start":1.0,`, `"start":"1",`, `"start":null,`},
		`"end":10`:    {`"end":1000000001`, `"end":1e2`, `"end":null`, `"end":0`},
		`"scope":"s"`: {`"scope":"bad id"`}, `"grain":"day"`: {`"grain":null`}, `"unit":"mm"`: {`"unit":""`},
	} {
		for _, replacement := range replacements {
			refuse(t, strings.Replace(in, from, replacement, 1))
			bad := strings.Replace(strings.Replace(sample, from, replacement, 1), "fragment", "denied", 1)
			refuse(t, input(`"beta"`, bad))
		}
	}
}

func TestLimits(t *testing.T) {
	needs := []string{`"alpha"`}
	for i := 1; i < 64; i++ {
		needs = append(needs, fmt.Sprintf(`"n%d"`, i))
	}
	var records []string
	for i := 0; i < 128; i++ {
		records = append(records, strings.Replace(sample, `"a"`, fmt.Sprintf(`"r%047d"`, i), 1))
	}
	list := strings.Join(needs, ",")
	in := input(list, records...)
	in += strings.Repeat(" ", (256<<10)-len(in))
	got := output(t, in)
	if strings.Count(got, `"measure"`) != 64 || strings.Count(got, `"gaps":[]`) != 128 {
		t.Fatal("missing items at the limits")
	}
	refuse(t, in+"\n")
	refuse(t, input(list+`,"more"`, records...))
	refuse(t, input(list, append(records, sample)...))
}
