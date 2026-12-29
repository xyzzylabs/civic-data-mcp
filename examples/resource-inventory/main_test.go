package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"resource_inventory/v1","resources":[{"id":"item-1","name":"2024.csv","format":"CSV","url":"https://example.org/1"}]}`
const expected = `{"schema":"resource_inventory_result/v1","items":[{"id":"item-1","name":"2024.csv","format":"CSV","url_sha256":"18c17418f5ad82f063ef70de0bd2d3e70f46d701025a3c07870b844c5ef90448"}]}` + "\n"

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid resource inventory\n" {
			t.Fatalf("unexpected refusal: exit %d, stdout bytes %d, stderr bytes %d", code, out.Len(), stderr.Len())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("unexpected inventory: exit %d, stdout bytes %d, stderr bytes %d", code, out.Len(), stderr.Len())
	}
}

func withURL(value string) string {
	s, _ := json.Marshal(value)
	return strings.Replace(sample, `"https://example.org/1"`, string(s), 1)
}

func TestOrderingAndUnicode(t *testing.T) {
	check(t, `{"resources":[],"schema":"resource_inventory/v1"}`,
		`{"schema":"resource_inventory_result/v1","items":[]}`+"\n")
	const a = `{"id":"A","name":"Série Δ","format":"CsV","url":"https://example.org/1"}`
	const b = `{"url":"https://example.org/2","format":"Json","name":"東京","id":"a"}`
	const want = `{"schema":"resource_inventory_result/v1","items":[{"id":"A","name":"Série Δ","format":"CsV","url_sha256":"18c17418f5ad82f063ef70de0bd2d3e70f46d701025a3c07870b844c5ef90448"},{"id":"a","name":"東京","format":"Json","url_sha256":"5691104f7e942e71e952a82b2e58c861b3c0c4b1087ff1ac3ce9afb893c0f500"}]}` + "\n"
	for _, items := range []string{a + "," + b, b + "," + a} {
		check(t, `{"schema":"resource_inventory/v1","resources":[`+items+`]}`, want)
	}
	check(t, strings.Replace(sample, "2024.csv", `\ud83d\udfe2`, 1), strings.Replace(expected, "2024.csv", "🟢", 1))
}

func TestExactURLBytes(t *testing.T) {
	check(t, sample, expected)
	check(t, strings.Replace(sample, "https://example.org/1", `https:\/\/example.org\/\u0031`, 1), expected)
	const original = "18c17418f5ad82f063ef70de0bd2d3e70f46d701025a3c07870b844c5ef90448"
	// Digests are pinned independently of the projection code.
	for url, hash := range map[string]string{
		"https://example.org/2":      "5691104f7e942e71e952a82b2e58c861b3c0c4b1087ff1ac3ce9afb893c0f500",
		"https://example.org/é":      "81812f9caf93e78fe1f589737eb0ffb6a95064dd4da8ef9553b7f497ef246a27",
		"https://example.org/%C3%A9": "00f19d90ed1c34ec300f5bce012ef88980f9632903bab8c43e2c8fd1c0a8eda2",
	} {
		check(t, withURL(url), strings.Replace(expected, original, hash, 1))
	}
	for _, s := range []string{"HTTPS://EXAMPLE.org", "https://[2001:db8::1]:443/a", "https://example.org:8443/a%20b%3Fc%23d"} {
		if !validURL(s) {
			t.Error("valid HTTPS URL rejected")
		}
	}
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, expected)
	check(t, full+" ", "")
	for _, pair := range [][2]string{{"item-1", strings.Repeat("_", 80)}, {"2024.csv", strings.Repeat("é", 128)}, {"CSV", strings.Repeat("é", 16)}} {
		check(t, strings.Replace(sample, pair[0], pair[1], 1), strings.Replace(expected, pair[0], pair[1], 1))
		check(t, strings.Replace(sample, pair[0], pair[1]+"x", 1), "")
	}
	const base = "https://example.org/"
	url := base + strings.Repeat("x", 2048-len(base))
	if _, ok := convert(strings.NewReader(withURL(url))); !ok {
		t.Fatal("maximum URL length rejected")
	}
	check(t, withURL(url+"x"), "")

	var items []string
	for i := 1024; i > 0; i-- {
		items = append(items, fmt.Sprintf(`{"id":"r%04d","name":"file","format":"CSV","url":"https://example.org/1"}`, i))
	}
	batch := func() string {
		return `{"schema":"resource_inventory/v1","resources":[` + strings.Join(items, ",") + `]}`
	}
	got, ok := convert(strings.NewReader(batch()))
	if !ok || len(got.Items) != 1024 || got.Items[0].ID != "r0001" || got.Items[1023].ID != "r1024" {
		t.Fatal("expected 1024 sorted items")
	}
	items = append(items, strings.Replace(items[0], "r1024", "r1025", 1))
	check(t, batch(), "")
}

func TestInvalidURLs(t *testing.T) {
	for _, s := range []string{
		"", "/file", "//example.org/x", "http://example.org", "https:opaque", "https://", "https:///file",
		"https://:443/file", "https://user@example.org", "https://user:pass@example.org", "https://@example.org",
		"https://example.org/?q=x", "https://example.org/?", "https://example.org/#", "https://example.org/path#x",
		"https://example.org:bad/x", "https://example.org:65536", "https://example.org:", "https://host:42:43",
		"https://[invalid]/", "https://[::1", "https://example.org/percent%2",
		"https://example.org/a b", "https://example.org/a\u00a0b", "https://example.org/\n", "https://example.org/\x00",
		"https://example.org/\u0085", "https://example.org/\\other", "https://example.org/<x>",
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
		{`"resource_inventory/v1"`, `"resource_inventory/v2"`},
		{`"resources"`, `"extra":0,"resources"`},
		{`"resources"`, `"resources":[],"resources"`},
		{`"id"`, `"id":"b","\u0069d"`},
		{`"id"`, `"ID"`},
		{`"name"`, `"extra":true,"name"`},
		{`"format":"CSV",`, ""},
		{`"CSV"`, "null"},
		{`"CSV"`, "1"},
		{`"CSV"`, `"C\tV"`},
		{`"CSV"`, `"https://example.org/1"`},
		{`"item-1"`, `""`},
		{`"item-1"`, `"a.b"`},
		{`"item-1"`, `"é"`},
		{`"2024.csv"`, `""`},
		{`"2024.csv"`, `" filename"`},
		{`"2024.csv"`, `"filename\u3000"`},
		{"2024.csv", `a\nb`},
		{"2024.csv", `a\u007fb`},
		{"2024.csv", `a\ud800`},
		{"2024.csv", `a\udc00\ud800`},
		{"2024.csv", "a\xff"},
		{"2024.csv", "source HTTPS://example.org/1"},
		{`"https://example.org/1"`, "null"},
		{`}]}`, `},null]}`},
		{`}]}`, `},{"id":"item-1","name":"other","format":"JSON","url":"https://example.org/2"}]}`},
	} {
		check(t, strings.Replace(sample, change[0], change[1], 1), "")
	}
}
