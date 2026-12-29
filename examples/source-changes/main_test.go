package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

var (
	first  = strings.Repeat("a", 64)
	second = strings.Repeat("b", 64)
)

func request(id, coverage, content, credit string) string {
	return fmt.Sprintf(`{"schema":"compare_source/v1","id":%q,"coverage":%q,"before":{"content":%q,"credit":%q},"after":{"content":%q,"credit":%q}}`,
		id, coverage, first, second, content, credit)
}

func TestChanges(t *testing.T) {
	for _, tc := range []struct{ coverage, content, credit, changes string }{
		{"complete", first, second, `[]`},
		{"complete", second, second, `["content"]`},
		{"complete", first, first, `["credit"]`},
		{"complete", second, first, `["content","credit"]`},
		{"incomplete", second, first, `[]`},
	} {
		in := request("item_1-a", tc.coverage, tc.content, tc.credit)
		want := fmt.Sprintf(`{"schema":"source_change/v1","id":"item_1-a","kind":"data","coverage":%q,"changes":%s}`, tc.coverage, tc.changes)
		var out bytes.Buffer
		if err := run(nil, strings.NewReader(in), &out); err != nil || out.String() != want+"\n" {
			t.Fatalf("expected %s, got %q with error %v", want, out.String(), err)
		}
	}
}

func TestRefusals(t *testing.T) {
	in := request("alpha", "incomplete", second, first)
	refuse := func(input string, args ...string) {
		t.Helper()
		var out bytes.Buffer
		if run(args, strings.NewReader(input), &out) == nil || out.Len() != 0 {
			t.Fatal("invalid comparison did not fail cleanly")
		}
	}
	refuse(in, "unexpected")
	for _, bad := range []string{"", "null", "[]", "{}", in[:len(in)-1], in + " null", in + in, in + "\xff"} {
		refuse(bad)
	}
	for from, replacements := range map[string][]string{
		`"compare_source/v1"`: {`"compare_source/v2"`, "null"},
		`"id":"alpha",`:       {"", `"id":null,`, `"ID":"alpha",`, `"id":"alpha","\u0069d":"alpha",`, `"id":"alpha","kind":"data",`},
		`"incomplete"`:        {`"partial"`, "null", "false"},
		`"before"`:            {`"Before"`, `"other"`, `"before":null,"before"`},
		`"after":{`:           {`"after":null,"other":{`, `"after":{"publisher":"extra",`},
		`"content"`:           {`"Content"`, `"content":null,"content"`, `"other"`},
		`"` + first + `"`:     {"null", "123", "[]", `""`, `"` + strings.ToUpper(first) + `"`},
	} {
		for _, replacement := range replacements {
			refuse(strings.Replace(in, from, replacement, 1))
		}
	}
	for _, id := range []string{"", "A", "1a", "a.b", "a\n", "α", strings.Repeat("a", 49)} {
		refuse(request(id, "complete", first, second))
	}
	for _, bad := range []string{"", first[:63], first + "a", strings.Repeat("g", 64)} {
		refuse(request("x", "incomplete", bad, second))
		refuse(request("x", "incomplete", first, bad))
	}
}

func TestInputLimit(t *testing.T) {
	in := request("a"+strings.Repeat("0", 47), "complete", first, second)
	in += strings.Repeat(" ", (256<<10)-len(in))
	var out bytes.Buffer
	if err := run(nil, strings.NewReader(in), &out); err != nil || out.Len() == 0 {
		t.Fatal("rejected input at the limit")
	}
	out.Reset()
	if err := run(nil, strings.NewReader(in+"\n"), &out); err == nil || out.Len() != 0 {
		t.Fatal("accepted oversized input")
	}
}
