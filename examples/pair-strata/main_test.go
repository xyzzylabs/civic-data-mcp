package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"strata_request/v1","rows":[{"id":"a","keys":["k1","m1"],"values":[32,7]},{"id":"b","keys":["k1","m1"],"values":[35,5]}],"widths":[10,1]}`

func input(widths string, rows ...string) string {
	return fmt.Sprintf(`{"widths":[%s],"rows":[%s],"schema":"strata_request/v1"}`, widths, strings.Join(rows, ","))
}

func check(t *testing.T, raw, want string) {
	t.Helper()
	var out bytes.Buffer
	err := run(nil, strings.NewReader(raw), &out)
	if err != nil || out.String() != `{"schema":"strata_result/v1","rows":[`+want+"]}\n" {
		t.Fatalf("unexpected result: %v %q", err, out.String())
	}
}

func TestBoundariesAndOrder(t *testing.T) {
	check(t, sample, `{"id":"a","group":"a"},{"id":"b","group":"b"}`)
	const a = `{"id":"a_","keys":["k","k"],"values":[9,7]}`
	const b = `{"id":"a-","keys":["k","k"],"values":[0,5]}`
	const c = `{"keys":["k","k"],"values":[10,5],"id":"c"}`
	const d = `{"values":[19,9],"id":"d","keys":["k","k"]}`
	const e = `{"id":"e","keys":["k","k"],"values":[0,10]}`
	const want = `{"id":"a-","group":"a-"},{"id":"a_","group":"a-"},{"id":"c","group":"c"},{"id":"d","group":"c"},{"id":"e","group":"e"}`
	check(t, input("10,5", e, d, a, c, b), want)
	check(t, input("10,5", b, c, d, e, a), want)
}

func TestExactKeysAndTupleBoundaries(t *testing.T) {
	check(t, input("",
		`{"id":"z","keys":["a_b","c"],"values":[]}`,
		`{"id":"b","keys":["a","b_c"],"values":[]}`,
		`{"id":"a","keys":["a_b","c"],"values":[]}`,
		`{"id":"c","keys":["c","a_b"],"values":[]}`),
		`{"id":"a","group":"a"},{"id":"b","group":"b"},{"id":"c","group":"c"},{"id":"z","group":"a"}`)
	check(t, input("1,1",
		`{"id":"a","keys":["x"],"values":[1,23]}`,
		`{"id":"b","keys":["x"],"values":[12,3]}`),
		`{"id":"a","group":"a"},{"id":"b","group":"b"}`)
}

func refuse(t *testing.T, raw string, args ...string) {
	t.Helper()
	var out bytes.Buffer
	if run(args, strings.NewReader(raw), &out) == nil || out.Len() != 0 {
		t.Fatal("invalid request must fail without a result")
	}
}

func TestRefusals(t *testing.T) {
	refuse(t, sample, "extra")
	for _, bad := range []string{"", "null", "[]", "{}", sample + sample, sample + " null", sample[:len(sample)-1], sample + "\xff",
		input(""), input("", `{"id":"x","keys":["k"],"values":[]}`)} {
		refuse(t, bad)
	}
	for from, replacements := range map[string][]string{
		`"schema":"strata_request/v1",`: {"", `"schema":"strata_request/v2",`, `"schema":null,`, `"schema":"strata_request/v1","extra":0,`},
		`"rows":`:                       {`"Rows":`, `"rows":[],"r\u006fws":`, `"rows":null,"other":`},
		`"id":"a",`:                     {"", `"id":null,`, `"id":"b",`, `"id":"a","id":"a",`, `"ID":"a",`, `"id":"0",`, `"id":"a.b",`, `"id":"` + strings.Repeat("a", 49) + `",`},
		`"keys":`:                       {`"Keys":`, `"extra":null,"keys":`},
		`["k1","m1"]`:                   {`null`, `[null,"m"]`, `[]`, `["k"]`, `["A","b"]`, `["a","b","c","d","e","f","g"]`},
		`,"values":[32,7]`:              {"", `,"values":null`, `,"values":[0]`, `,"values":[null,0]`},
		`[32,7]`:                        {`[true,0]`, `["0",0]`, `[-1,0]`, `[1.0,2]`, `[1e2,0]`, `[1000000001,0]`, `[999999999999999999999,0]`},
		`,"widths":[10,1]`:              {"", `,"widths":null`, `,"widths":[]`, `,"widths":[0,1]`, `,"widths":[1,null]`, `,"widths":[1,1000000001]`},
	} {
		for _, replacement := range replacements {
			refuse(t, strings.Replace(sample, from, replacement, 1))
		}
	}
}

func TestLimits(t *testing.T) {
	const widths = "1000000000,1,1,1,1,1"
	var rows, want []string
	for i := 0; i < 512; i++ {
		id := fmt.Sprintf("r%047d", i)
		rows = append(rows, fmt.Sprintf(`{"id":"%s","keys":["k","k","k","k","k","k"],"values":[1000000000,0,0,0,0,0]}`, id))
		want = append(want, fmt.Sprintf(`{"id":"%s","group":"r%047d"}`, id, 0))
	}
	raw := input(widths, rows...)
	raw += strings.Repeat(" ", (256<<10)-len(raw))
	check(t, raw, strings.Join(want, ","))
	refuse(t, raw+"\n")
	refuse(t, input(widths, append(rows, strings.Replace(rows[0], "r0", "z0", 1))...))
	seven := strings.ReplaceAll(input(widths, rows[0], rows[1]), "0,0,0,0,0]", "0,0,0,0,0,0]")
	refuse(t, strings.Replace(seven, widths, widths+",1", 1))
}
