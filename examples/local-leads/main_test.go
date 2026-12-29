package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"id":"register","title":"Daily total","text":"","family":"office","measure":"total","locator":"tables/register","access":"fragment"}`
const emptyPage = `{"schema":"lead_page/v1","provider":"data","hits":[]}` + "\n"

func request(terms string, records ...string) string {
	return fmt.Sprintf(`{"schema":"lead_query/v1","terms":[%s],"records":[%s]}`, terms, strings.Join(records, ","))
}

func output(t *testing.T, input string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(nil, strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestAccessAndOrder(t *testing.T) {
	const metadata = `{"id":"alpha","title":"Daily total","text":"","family":"office","measure":"total","locator":"a","access":"metadata"}`
	const hidden = `{"id":"hidden","title":"Daily total","text":"","family":"office","measure":"total","locator":"b","access":"denied"}`
	const fragment = `{"id":"detail","title":"","text":"Café entries","family":"office","measure":"total","locator":"c","access":"fragment"}`
	both := strings.Replace(sample, `"text":""`, `"text":"Café"`, 1)
	want := `{"schema":"lead_page/v1","provider":"data","hits":[` +
		`{"id":"alpha","family":"office","measure":"total","locator":"a","access":"metadata","matched_in":"title"},` +
		`{"id":"detail","family":"office","measure":"total","locator":"c","access":"fragment","matched_in":"text"},` +
		`{"id":"register","family":"office","measure":"total","locator":"tables/register","access":"fragment","matched_in":"title"}]}` + "\n"
	for _, input := range []string{
		request(`"CAFÉ","daily"`, both, fragment, hidden, metadata),
		request(`"daily","CAFÉ"`, metadata, hidden, fragment, both),
	} {
		if got := output(t, input); got != want {
			t.Fatalf("unexpected page: %s", got)
		}
	}
}

func TestDecodedTermUniqueness(t *testing.T) {
	row := strings.Replace(sample, "Daily total", "Repair total", 1)
	want := output(t, request(`"repair"`, row))
	if strings.Count(want, `"matched_in":"title"`) != 1 {
		t.Fatal("expected one title hit")
	}
	for _, terms := range []string{`"Repair","repair"`, `"repair","Repair"`} {
		if got := output(t, request(terms, row)); got != want {
			t.Fatalf("case variants changed the hit list: %s", got)
		}
	}
	refuse(t, request(`"repair","repair"`, row))
	refuse(t, request(`"repair","\u0072epair"`, row))
}

func TestLiteralAndEmpty(t *testing.T) {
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
	for _, s := range []string{request(`"FÉ-"`, row), request(`"\ud83d\udcc8"`, strings.Replace(sample, "Daily total", "📈", 1))} {
		if got := output(t, s); !strings.Contains(got, `"matched_in":"title"`) {
			t.Fatal(got)
		}
	}
}

func refuse(t *testing.T, input string, args ...string) {
	t.Helper()
	var out bytes.Buffer
	if run(args, strings.NewReader(input), &out) == nil || out.Len() != 0 {
		t.Fatal("accepted invalid request or emitted a partial page")
	}
}

func TestRefusals(t *testing.T) {
	in := request(`"daily"`, sample)
	refuse(t, in, "unexpected")
	for _, bad := range []string{"", "[]", "null", "{}", in + " {}", in + " null", in[:len(in)-1], request("", sample), request(`"x"`, sample, sample)} {
		refuse(t, bad)
	}
	for from, replacements := range map[string][]string{
		`"schema":"lead_query/v1",`: {"", `"schema":"lead_query/v2",`, `"schema":"lead_query/v1","extra":0,`},
		`"terms"`:                   {`"Terms"`, `"terms":[],"t\u0065rms"`},
		`["daily"]`:                 {`null`, `[null]`, `[true]`, `[" \t"]`, `["a","a"]`, `["` + strings.Repeat("é", 64) + `x"]`},
		`"records":`:                {`"records":null,"other":`},
		`[` + sample + `]`:          {"null", "[null]", "{}"},
		`"id":"register",`:          {"", `"id":"a","id":"b",`, `"ID":"a",`, `"id":"A",`, `"id":"` + strings.Repeat("a", 49) + `",`},
		`"title":"Daily total"`:     {`"title":null`, `"title":false`, `"title":"a\nb"`, `"title":"\ud800"`, `"title":"\udc00"`, `"title":"` + "\xff" + `"`, `"title":"` + strings.Repeat("a", 8193) + `"`},
		`"text":""`:                 {`"text":null`, `"text":"\u0085"`, `"text":"` + strings.Repeat("é", 4097) + `"`, `"text":"","url":"x"`},
		`"family":"office"`:         {`"family":"0"`, `"family":null`},
		`"measure":"total"`:         {`"measure":"a.b"`},
		`"tables/register"`:         {`"/a"`, `"a.b"`, `"` + strings.Repeat("x", 97) + `"`},
		`"fragment"`:                {`"unknown"`, `"Fragment"`, "null"},
	} {
		for _, replacement := range replacements {
			refuse(t, strings.Replace(in, from, replacement, 1))
		}
	}
	for _, access := range []string{"metadata", "denied"} {
		bad := strings.Replace(`{"id":"b","title":"","text":"x","family":"f","measure":"m","locator":"r","access":"fragment"}`, "fragment", access, 1)
		refuse(t, request(`"daily"`, sample, bad))
	}
}

func TestLimits(t *testing.T) {
	terms := []string{`"` + strings.Repeat("é", 64) + `"`}
	for i := 1; i < 16; i++ {
		terms = append(terms, fmt.Sprintf(`"term%d"`, i))
	}
	records := []string{strings.NewReplacer(`"register"`, `"`+strings.Repeat("a", 48)+`"`, "tables/register", strings.Repeat("x", 96), "Daily total", strings.Repeat("é", 4096), `"text":""`, `"text":"`+strings.Repeat("b", 8192)+`"`).Replace(sample)}
	for i := 1; i < 128; i++ {
		records = append(records, strings.Replace(sample, "register", fmt.Sprintf("item%d", i), 1))
	}
	list := strings.Join(terms, ",")
	in := request(list, records...)
	in += strings.Repeat(" ", (256<<10)-len(in))
	if got := output(t, in); strings.Count(got, `"matched_in"`) != 1 {
		t.Fatal("unexpected hits at input limits")
	}
	refuse(t, in+"\n")
	refuse(t, request(list+`,"more"`, records...))
	refuse(t, request(list, append(records, sample)...))
}
