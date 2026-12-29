package main

import (
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"use_terms/v1","sources":[{"id":"a","kind":"dataset","allow":["analyze"],"deny":["redistribute"],"credit":true}]}`
const sampleResult = `{"schema":"use_inputs/v1","sources":[{"id":"a","allow":["analyze"],"deny":["redistribute"],"credit":true}]}` + "\n"

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid usage terms\n" {
			t.Fatalf("unexpected refusal: code %d, stdout %q, stderr %q", code, out.String(), stderr.String())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("code %d, stdout %q, stderr %q, want %q", code, out.String(), stderr.String(), want)
	}
}

func TestDecisionsAndOrder(t *testing.T) {
	check(t, sample, sampleResult)
	const unknown = `{"id":"a-2","kind":"dataset","allow":[],"deny":[],"credit":false}`
	const mixed = `{"kind":"dataset","id":"a_1","deny":["send_model","acquire","redistribute"],"allow":["retain","deliver_aggregate","analyze"],"credit":true}`
	const sorted = `{"credit":true,"allow":["analyze","deliver_aggregate","retain"],"deny":["acquire","redistribute","send_model"],"kind":"dataset","id":"a_1"}`
	const want = `{"schema":"use_inputs/v1","sources":[{"id":"a-2","allow":[],"deny":[],"credit":false},{"id":"a_1","allow":["analyze","deliver_aggregate","retain"],"deny":["acquire","redistribute","send_model"],"credit":true}]}` + "\n"
	check(t, `{"schema":"use_terms/v1","sources":[`+mixed+","+unknown+`]}`, want)
	check(t, `{"sources":[`+unknown+","+sorted+`],"schema":"use_terms/v1"}`, want)
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, sampleResult)
	check(t, full+" ", "")

	id := strings.Repeat("a", 48)
	check(t, strings.Replace(sample, `"a"`, `"`+id+`"`, 1), strings.Replace(sampleResult, `"a"`, `"`+id+`"`, 1))
	check(t, strings.Replace(sample, `"a"`, `"`+id+`a"`, 1), "")

	var records, expected []string
	for i := 0; i < 65; i++ {
		records = append(records, fmt.Sprintf(`{"id":"s%02d","kind":"dataset","allow":[],"deny":[],"credit":true}`, i))
		expected = append(expected, fmt.Sprintf(`{"id":"s%02d","allow":[],"deny":[],"credit":true}`, i))
	}
	check(t, `{"schema":"use_terms/v1","sources":[`+strings.Join(records[:64], ",")+`]}`,
		`{"schema":"use_inputs/v1","sources":[`+strings.Join(expected[:64], ",")+`]}`+"\n")
	check(t, `{"schema":"use_terms/v1","sources":[`+strings.Join(records, ",")+`]}`, "")
}

func TestRefusals(t *testing.T) {
	check(t, sample, "", "unexpected")
	for _, input := range []string{"", "null", "[]", "{}", sample[:len(sample)-1], sample + "{}", sample + "\xff", `{"schema":"use_terms/v1","sources":[]}`} {
		check(t, input, "")
	}
	for _, change := range [][2]string{
		{`"schema"`, `"Schema"`},
		{`"sources"`, `"sources":[],"sources"`},
		{`"sources"`, `"extra":false,"sources"`},
		{`"use_terms/v1"`, `"use_terms/v2"`},
		{`"kind":"dataset",`, ``},
		{`"dataset"`, `"Dataset"`},
		{`"dataset"`, `"other"`},
		{`"id"`, `"id":"b","\u0069d"`},
		{`"a"`, `"A"`},
		{`"a"`, `"1a"`},
		{`"a"`, `null`},
		{`"a"`, `"a\n"`},
		{`"allow"`, `"Allow"`},
		{`"allow":["analyze"],`, ``},
		{`"deny":["redistribute"],`, ``},
		{`["analyze"]`, `null`},
		{`["analyze"]`, `[null]`},
		{`["analyze"]`, `"analyze"`},
		{`["analyze"]`, `["analyze","analyze"]`},
		{`["analyze"]`, `["Analyze"]`},
		{`["analyze"]`, `["publish"]`},
		{`["redistribute"]`, `["redistribute","redistribute"]`},
		{`["redistribute"]`, `["analyze"]`},
		{`["redistribute"]`, `["invalid"]`},
		{`,"credit":true`, ``},
		{`"credit"`, `"credit":true,"credit"`},
		{`"credit"`, `"other":false,"credit"`},
		{`true`, `null`},
		{`true`, `1`},
		{`true`, `"true"`},
		{`}]}`, `},{"id":"a","kind":"dataset","allow":[],"deny":[],"credit":false}]}`},
		{`}]}`, `},null]}`},
	} {
		t.Run(change[0]+"_to_"+change[1], func(t *testing.T) {
			check(t, strings.Replace(sample, change[0], change[1], 1), "")
		})
	}
}
