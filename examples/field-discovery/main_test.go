package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"field_query/v1","concepts":[{"id":"amount","aliases":["total_count","count"]}],"layers":[{"id":"a","fields":["TotalCount","Item_ID"]}]}`

func input(concepts, layers string) string {
	return fmt.Sprintf(`{"schema":"field_query/v1","concepts":[%s],"layers":[%s]}`, concepts, layers)
}

func output(t *testing.T, raw string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(nil, strings.NewReader(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestWholeNamesAndOrder(t *testing.T) {
	const amounts = `{"id":"amount","aliases":["total_count","count"]}`
	const codes = `{"id":"code","aliases":["item_id"]}`
	const found = `{"id":"x-","fields":["Item_ID","total_count","TotalCount","_T__OTAL_COUNT_","COUNT"]}`
	const missed = `{"id":"x_","fields":["discount","count_extra","total","___"]}`
	const empty = `{"fields":[],"id":"x0"}`
	want := `{"schema":"field_hits/v1","items":[{"id":"x-","matched":["amount","code"]},{"id":"x0","matched":[]},{"id":"x_","matched":[]}]}` + "\n"
	for _, raw := range []string{
		input(codes+","+amounts, missed+","+found+","+empty),
		input(amounts+","+codes, empty+","+missed+","+found),
	} {
		if got := output(t, raw); got != want {
			t.Fatalf("unexpected page: %s", got)
		}
	}
	if got := output(t, input(amounts, "")); got != `{"schema":"field_hits/v1","items":[]}`+"\n" {
		t.Fatal(got)
	}
}

func refuse(t *testing.T, raw string, args ...string) {
	t.Helper()
	var out bytes.Buffer
	if run(args, strings.NewReader(raw), &out) == nil || out.Len() != 0 {
		t.Fatal("invalid input must fail without a page")
	}
}

func TestRefusals(t *testing.T) {
	refuse(t, sample, "extra")
	for _, bad := range []string{"", "[]", "null", "{}", sample + " {}", sample + " null", sample[:len(sample)-1], sample + "\xff", input("", ""),
		input(`{"id":"a","aliases":["x"]},{"id":"a","aliases":["y"]}`, ""),
		input(`{"id":"a","aliases":["a_b"]},{"id":"b","aliases":["ab"]}`, ""),
		input(`{"id":"a","aliases":["x"]},{"id":"b","aliases":["x"]}`, ""),
		input(`{"id":"a","aliases":["x"]}`, `{"id":"b","fields":[]},{"id":"b","fields":[]}`),
	} {
		refuse(t, bad)
	}
	for from, replacements := range map[string][]string{
		`"schema":"field_query/v1",`: {"", `"schema":"field_query/v2",`, `"schema":"field_query/v1","extra":0,`},
		`"concepts"`:                 {`"Concepts"`, `"concepts":[],"con\u0063epts"`},
		`"layers"`:                   {`"Layers"`, `"layers":null,"other"`},
		`[{"id":"a","fields":["TotalCount","Item_ID"]}]`: {"null", "[null]", "{}"},
		`"id":"amount",`:           {"", `"ID":"a",`, `"id":"a","id":"a",`, `"id":null,`, `"id":"0",`, `"id":"a.b",`, `"id":"` + strings.Repeat("a", 49) + `",`},
		`"id":"a"`:                 {`"id":"A"`, `"id":false`, `"id":"a","extra":0`, `"id":""`},
		`["total_count","count"]`:  {"null", "[]", "[null]", `["x","x"]`, `["x_","x"]`, `["a_b","a__b"]`, `["Count"]`, `["_x"]`, `["a-b"]`, `["` + strings.Repeat("a", 65) + `"]`},
		`["TotalCount","Item_ID"]`: {"null", "[null]", "[3]", `["Total","Total"]`, `["x","\u0078"]`, `["1x"]`, `["a-b"]`, `["é"]`, `[""]`, `["` + strings.Repeat("A", 129) + `"]`},
	} {
		for _, replacement := range replacements {
			refuse(t, strings.Replace(sample, from, replacement, 1))
		}
	}
}

func TestLimits(t *testing.T) {
	var concepts, layers []string
	for i := 0; i < 32; i++ {
		var aliases []string
		for j := 0; j < 32; j++ {
			aliases = append(aliases, fmt.Sprintf(`"v%02d%061d"`, i, j))
		}
		concepts = append(concepts, fmt.Sprintf(`{"id":"a%047d","aliases":[%s]}`, i, strings.Join(aliases, ",")))
	}
	for i := 0; i < 64; i++ {
		var fields []string
		for j := 0; j < 128; j++ {
			fields = append(fields, fmt.Sprintf(`"F%d"`, j))
		}
		fields[0] = `"` + strings.Repeat("_", 128) + `"`
		layers = append(layers, fmt.Sprintf(`{"id":"l%047d","fields":[%s]}`, i, strings.Join(fields, ",")))
	}
	c, l := strings.Join(concepts, ","), strings.Join(layers, ",")
	raw := input(c, l)
	raw += strings.Repeat(" ", (256<<10)-len(raw))
	if got := output(t, raw); strings.Count(got, `"matched":[]`) != 64 {
		t.Fatal("missing layers at limits")
	}
	refuse(t, raw+"\n")
	refuse(t, input(c+`,{"id":"more","aliases":["unique"]}`, l))
	refuse(t, input(c, l+`,{"id":"more","fields":[]}`))
	refuse(t, input(strings.Replace(c, "]", `,"unique"]`, 1), l))
	refuse(t, input(c, strings.Replace(l, "]", `,"extra"]`, 1)))
}
