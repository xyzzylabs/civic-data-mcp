package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"id":"sample","family":"office","title":"Daily total","text":"","locator":"tables/total","access":"fragment","requires":[]}`
const emptyPage = `{"schema":"evidence_links/v1","provider":"data","hits":[]}` + "\n"

func request(terms string, records ...string) string {
	return fmt.Sprintf(`{"schema":"link_query/v1","terms":[%s],"records":[%s]}`, terms, strings.Join(records, ","))
}

func output(t *testing.T, input string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(nil, strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestAccessLinksAndOrder(t *testing.T) {
	const meta = `{"id":"a","family":"office","title":"Daily total","text":"","locator":"a","access":"metadata","requires":["hidden_link"]}`
	const hidden = `{"id":"b","family":"office","title":"Daily total","text":"","locator":"b","access":"denied","requires":["private_link"]}`
	const detail = `{"id":"c","family":"office","title":"","text":"Café entries","locator":"c","access":"fragment","requires":["other_provider"]}`
	both := strings.NewReplacer(`"text":""`, `"text":"Café"`, `[]`, `["z","a","external"]`).Replace(sample)
	reversed := strings.Replace(both, `["z","a","external"]`, `["external","a","z"]`, 1)
	want := `{"schema":"evidence_links/v1","provider":"data","hits":[` +
		`{"id":"a","family":"office","locator":"a","access":"metadata","matched_in":"title","requires":[]},` +
		`{"id":"c","family":"office","locator":"c","access":"fragment","matched_in":"text","requires":["other_provider"]},` +
		`{"id":"sample","family":"office","locator":"tables/total","access":"fragment","matched_in":"title","requires":["a","external","z"]}]}` + "\n"
	for _, input := range []string{
		request(`"CAFÉ","daily","Daily"`, both, detail, hidden, meta),
		request(`"Daily","daily","CAFÉ"`, meta, hidden, detail, reversed),
	} {
		if got := output(t, input); got != want {
			t.Fatalf("unexpected page: %s", got)
		}
	}
}

func TestLiteralTermsAndEmptyResults(t *testing.T) {
	row := strings.Replace(sample, "Daily total", "Café-a", 1)
	for _, s := range []string{
		request(`"daily"`), request(`"cafe"`, row), request(`"café a"`, row), request(`"café.*"`, row),
		request(`" café"`, row), request(`"daily"`, strings.Replace(sample, "fragment", "denied", 1)),
		request(`"daily"`, strings.Replace(sample, "Daily total", "", 1)),
	} {
		if got := output(t, s); got != emptyPage {
			t.Fatalf("expected empty hits, got %s", got)
		}
	}
	for _, s := range []string{
		request(`"FÉ-"`, row),
		request(`"ГОД","год"`, strings.Replace(sample, "Daily total", "Годовой", 1)),
		request(`"\ud83d\udcc8"`, strings.Replace(sample, "Daily total", "📈", 1)),
	} {
		if got := output(t, s); strings.Count(got, `"matched_in":"title","requires":[]`) != 1 {
			t.Fatal(got)
		}
	}
}

func refuse(t *testing.T, input string, args ...string) {
	t.Helper()
	var out bytes.Buffer
	if run(args, strings.NewReader(input), &out) == nil || out.Len() != 0 {
		t.Fatal("invalid request must fail without a page")
	}
}

func TestRefusals(t *testing.T) {
	in := request(`"daily"`, sample)
	refuse(t, in, "unexpected")
	for _, bad := range []string{"", "[]", "null", "{}", in + " {}", in + " null", in[:len(in)-1], request("", sample), request(`"x"`, sample, sample)} {
		refuse(t, bad)
	}
	for from, replacements := range map[string][]string{
		`"schema":"link_query/v1",`: {"", `"schema":"link_query/v2",`, `"schema":"link_query/v1","extra":0,`},
		`"terms"`:                   {`"Terms"`, `"terms":[],"t\u0065rms"`},
		`["daily"]`:                 {`null`, `[null]`, `[true]`, `[" \t"]`, `["a","a"]`, `["a","\u0061"]`, `["` + strings.Repeat("é", 64) + `x"]`},
		`[` + sample + `]`:          {"null", "[null]", "{}"},
		`"id":"sample",`:            {"", `"id":"a","id":"b",`, `"ID":"a",`, `"id":"A",`, `"id":"` + strings.Repeat("a", 49) + `",`},
		`"title":"Daily total"`:     {`"title":null`, `"title":"a\nb"`, `"title":"\ud800"`, `"title":"\udc00"`, `"title":"` + "\xff" + `"`, `"title":"` + strings.Repeat("a", 8193) + `"`},
		`"text":""`:                 {`"text":null`, `"text":"\u0085"`, `"text":"` + strings.Repeat("é", 4097) + `"`, `"text":"","measure":"total"`},
		`"family":"office"`:         {`"family":"0"`, `"family":null`},
		`"tables/total"`:            {`"/a"`, `"a.b"`, `"` + strings.Repeat("x", 97) + `"`},
		`"fragment"`:                {`"unknown"`, `"Fragment"`, "null"},
		`,"requires":[]`:            {"", `,"Requires":[]`, `,"requires":[],"require\u0073":[]`},
		`[]`:                        {"null", "[null]", "[3]", `["sample"]`, `["other","other"]`, `["external/id"]`, `["A"]`},
	} {
		for _, replacement := range replacements {
			refuse(t, strings.Replace(in, from, replacement, 1))
		}
	}
	for _, access := range []string{"metadata", "denied"} {
		other := strings.NewReplacer(`"sample"`, `"other"`, "fragment", access).Replace(sample)
		refuse(t, request(`"daily"`, sample, strings.Replace(other, `"text":""`, `"text":"x"`, 1)))
		refuse(t, request(`"daily"`, sample, strings.Replace(other, `[]`, `["other"]`, 1)))
	}
}

func TestLimits(t *testing.T) {
	var terms, links, rows []string
	for i := 0; i < 16; i++ {
		terms = append(terms, fmt.Sprintf(`"term%d"`, i))
		links = append(links, fmt.Sprintf(`"link%d"`, i))
	}
	terms[0] = `"` + strings.Repeat("é", 64) + `"`
	list := strings.Join(terms, ",")
	linked := strings.Replace(sample, "[]", "["+strings.Join(links, ",")+"]", 1)
	rows = append(rows, strings.NewReplacer(
		`"sample"`, `"`+strings.Repeat("a", 48)+`"`, "tables/total", strings.Repeat("x", 96),
		"Daily total", strings.Repeat("é", 4096), `"text":""`, `"text":"`+strings.Repeat("b", 8192)+`"`,
	).Replace(linked))
	for i := 1; i < 128; i++ {
		rows = append(rows, strings.Replace(sample, "sample", fmt.Sprintf("item%d", i), 1))
	}
	in := request(list, rows...)
	in += strings.Repeat(" ", (256<<10)-len(in))
	if got := output(t, in); strings.Count(got, `"matched_in"`) != 1 || strings.Count(got, `"link`) != 16 {
		t.Fatal("unexpected hits at input limits")
	}
	refuse(t, in+"\n")
	refuse(t, request(list+`,"more"`, rows...))
	refuse(t, request(list, append(rows, sample)...))
	refuse(t, request(list, strings.Replace(linked, "]", `,"extra"]`, 1)))
}
