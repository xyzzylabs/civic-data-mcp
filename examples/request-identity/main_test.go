package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"request_identity/v1","entries":[{"id":"a","url":"https://example.org/a?q=1#page=5"}]}`
const expected = `{"schema":"request_identity_result/v1","entries":[{"id":"a","key":"fbf9e7d59fa55e67f51cd5203f8afb90734fc4bfbd8358fd0931af57da0a86b7"}]}` + "\n"

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid request identity\n" {
			t.Fatalf("refusal: exit %d, stdout bytes %d, stderr bytes %d", code, out.Len(), stderr.Len())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("unexpected result: exit %d, stdout bytes %d, stderr bytes %d", code, out.Len(), stderr.Len())
	}
}

func withURL(value string) string {
	s, _ := json.Marshal(value)
	return strings.Replace(sample, `"https://example.org/a?q=1#page=5"`, string(s), 1)
}

func TestFragmentsAndJSONEscapes(t *testing.T) {
	check(t, sample, expected)
	for _, suffix := range []string{"", "#", "#page=1", "#page=7", "#first#second", "#章"} {
		check(t, withURL("https://example.org/a?q=1"+suffix), expected)
	}
	check(t, strings.Replace(sample, "https://example.org/a?q=1#", `https:\/\/example.org\/\u0061?q=1\u0023`, 1), expected)
}

func TestExactRequestVariants(t *testing.T) {
	const prefix = "https://example.org"
	seen := map[string]bool{}
	for i, s := range []string{
		"", "/", "/a", "/a/", "/./a", "//a", "/A", "/a?",
		"/a?q=1&b=2", "/a?b=2&q=1", "/a?q=1&q=2", "/a?q=2&q=1",
		"/a?q=%2f", "/a?q=%2F", "/a?q=/", "/a?q=+", "/a?q=%20",
		"/a%23section", "/é", "/%C3%A9", "/a?x=%23fragment",
	} {
		key, ok := requestKey(prefix + s)
		if !ok || seen[key] {
			t.Fatalf("request variant %d rejected or merged", i)
		}
		seen[key] = true
	}
	key, ok := requestKey("https://EXAMPLE.org/a")
	if !ok || seen[key] {
		t.Fatal("host spelling must be preserved")
	}
}

func TestOrdering(t *testing.T) {
	check(t, `{"entries":[],"schema":"request_identity/v1"}`,
		`{"schema":"request_identity_result/v1","entries":[]}`+"\n")
	const a = `{"id":"a0","url":"https://example.org/a?q=1#one"}`
	const b = `{"url":"https://example.org/a?q=2","id":"a_"}`
	const c = `{"id":"aa","url":"https://example.org/a?q=1#two"}`
	const want = `{"schema":"request_identity_result/v1","entries":[{"id":"a0","key":"fbf9e7d59fa55e67f51cd5203f8afb90734fc4bfbd8358fd0931af57da0a86b7"},{"id":"a_","key":"615f7bf0e203021beaaa084ed5a2bd32f04c2f3e3c12709ac6c7d082c158bb25"},{"id":"aa","key":"fbf9e7d59fa55e67f51cd5203f8afb90734fc4bfbd8358fd0931af57da0a86b7"}]}` + "\n"
	for _, items := range [][]string{{a, b, c}, {c, a, b}, {b, c, a}} {
		check(t, `{"entries":[`+strings.Join(items, ",")+`],"schema":"request_identity/v1"}`, want)
	}
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, expected)
	check(t, full+" ", "")
	id := strings.Repeat("a", 64)
	check(t, strings.Replace(sample, `"a"`, `"`+id+`"`, 1), strings.Replace(expected, `"a"`, `"`+id+`"`, 1))
	check(t, strings.Replace(sample, `"a"`, `"`+id+`a"`, 1), "")
	const base = "https://example.org/a?q=1#"
	url := base + strings.Repeat("x", 2048-len(base))
	check(t, withURL(url), expected)
	check(t, withURL(url+"x"), "")

	label := strings.Repeat("z", 63)
	host := strings.Repeat(label+".", 3) + strings.Repeat("a", 61)
	if !validHost(host) || validHost(host+"a") || validHost(label+"a.example.org") {
		t.Fatal("wrong DNS length limits")
	}

	var entries []string
	for i := 2048; i > 0; i-- {
		entries = append(entries, fmt.Sprintf(`{"id":"e%04d","url":"https://example.org/1"}`, i))
	}
	batch := func() string {
		return `{"schema":"request_identity/v1","entries":[` + strings.Join(entries, ",") + `]}`
	}
	got, ok := convert(strings.NewReader(batch()))
	if !ok || len(got.Entries) != 2048 || got.Entries[0].ID != "e0001" || got.Entries[2047].ID != "e2048" {
		t.Fatal("expected 2048 sorted entries")
	}
	entries = append(entries, strings.Replace(entries[0], "e2048", "e2049", 1))
	check(t, batch(), "")
}

func TestInvalidURLs(t *testing.T) {
	for _, s := range []string{
		"", "/file", "//example.org/x", "http://example.org", "HTTPS://example.org", "https:opaque", "https://", "https:///file",
		"https://:443/file", "https://user@example.org", "https://user:pass@example.org", "https://@example.org",
		"https://example.org:443", "https://example.org:", "https://example.org:bad",
		"https://localhost", "https://LOCALHOST", "https://sub.localhost", "https://127.0.0.1",
		"https://[::1]/", "https://[2001:db8::1]/", "https://127.1", "https://2130706433", "https://0x7f000001",
		"https://.example.org", "https://example..org", "https://example.org.", "https://-a.example", "https://a-.example",
		"https://not_valid.example", "https://é.example", "https://example.org/percent%2",
		"https://example.org/?q=%xy", "https://example.org/?q=%", "https://example.org/#bad%0",
		"https://example.org/a b", "https://example.org/a\u00a0b", "https://example.org/\n", "https://example.org/\x00",
		"https://example.org/?x=\u0085", "https://example.org/\\other", "https://example.org/#a\\b", "https://example.org/#a b",
	} {
		check(t, withURL(s), "")
	}
}

func TestRefusals(t *testing.T) {
	check(t, sample, "", "argument")
	for _, input := range []string{"", "null", "[]", "{}", sample[:len(sample)-1], sample + "{}", sample + "\xff"} {
		check(t, input, "")
	}
	for _, change := range [][2]string{
		{`"schema"`, `"Schema"`},
		{`"request_identity/v1"`, `"request_identity/v2"`},
		{`"entries"`, `"extra":0,"entries"`},
		{`"entries"`, `"entries":[],"entries"`},
		{`"id"`, `"id":"b","\u0069d"`},
		{`"id"`, `"ID"`},
		{`"url"`, `"extra":true,"url"`},
		{`"id":"a",`, ""},
		{`"a"`, `null`},
		{`"a"`, `"A"`},
		{`"a"`, `""`},
		{`"a"`, `"_a"`},
		{`"a"`, `"a-b"`},
		{`"a"`, `"a.b"`},
		{`"a"`, `"é"`},
		{`"a"`, `1`},
		{"page=5", `\ud800`},
		{"page=5", `\udc00\ud800`},
		{"page=5", "a\xff"},
		{`"https://example.org/a?q=1#page=5"`, "null"},
		{`}]}`, `},null]}`},
		{`}]}`, `},{"id":"a","url":"https://example.org/2"}]}`},
	} {
		check(t, strings.Replace(sample, change[0], change[1], 1), "")
	}
}
