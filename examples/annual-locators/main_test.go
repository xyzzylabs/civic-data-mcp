package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const sample = `{"schema":"annual_locations/v1","csv":"year,genre,count\n2024,A,5\n","year":"year","group":"genre"}`
const expected = `{"schema":"annual_locations_result/v1","digest":"49197a9126b0d40b4c96aa9ff1ed43ae4c62b41d89787164701a18758fc89f5e","rows":[{"record":1,"year":2024,"group":"A","start":17,"end":25,"digest":"de4297d0777bb7cd570eade693baa80d892e1e218b1591fb7bd1da6f8c9ebff6"}]}` + "\n"
const header = "year,genre,count\n"

func request(text string) string {
	s, _ := json.Marshal(text)
	return strings.Replace(sample, `"year,genre,count\n2024,A,5\n"`, string(s), 1)
}

func TestCommand(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	for _, input := range []string{sample, full, strings.Replace(sample, "A", `\u0041`, 1)} {
		var out, stderr strings.Builder
		code := run(nil, strings.NewReader(input), &out, &stderr)
		if code != 0 || out.String() != expected || stderr.Len() != 0 {
			t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
		}
	}
}

func TestByteSpans(t *testing.T) {
	const h = "année,жанр,note\r\n"
	const a = "2024,\"É, \"\"A\"\"\",\"one\r\n\r\n\"\"two\"\"\""
	const b = "1900,東京,end"
	// Digests are pinned to the original UTF-8 bytes, including CSV quoting.
	const aHash = "9ccec899d638c4945eb9f6ae32b20f75d6525b39bb5c40b20cb506f0482cf142"
	const bHash = "4a34c0d156991dd4b7b3deb333630144aa99897d64444bb7ead0355465c3b52d"
	for _, tc := range []struct {
		name, text, hash string
		rows             []row
		raw              []string
	}{
		{"no final newline", h + a + "\r\n" + b, "ec3be1f23f8c77719bfdad5ce457a767091eefce77b36f770cf92fc637327c31",
			[]row{{1, 2024, `É, "A"`, 22, 55, aHash}, {2, 1900, "東京", 57, 72, bHash}}, []string{a, b}},
		{"reordered", h + b + "\n" + a + "\r\n", "20d9686890c70beb6e906b137bb150756ebc5366df87939429eb2a0db76370fd",
			[]row{{1, 1900, "東京", 22, 37, bHash}, {2, 2024, `É, "A"`, 38, 71, aHash}}, []string{b, a}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := project(query{csv: tc.text, year: "année", group: "жанр"})
			if !ok || got.Digest != tc.hash || !slices.Equal(got.Rows, tc.rows) {
				t.Fatalf("unexpected result %+v", got)
			}
			for i, r := range got.Rows {
				if tc.text[r.Start:r.End] != tc.raw[i] {
					t.Fatalf("wrong bytes for record %d", r.Record)
				}
			}
		})
	}
}

func TestRecordTerminators(t *testing.T) {
	const body = "2024,A,\"one\n\ntwo\""
	files := map[string]bool{}
	var first row
	for _, suffix := range []string{"", "\n", "\r\n"} {
		got, ok := convert(strings.NewReader(request(header + body + suffix)))
		if !ok || len(got.Rows) != 1 || files[got.Digest] {
			t.Fatal("expected a distinct whole-file digest for each terminator")
		}
		files[got.Digest] = true
		if suffix == "" {
			first = got.Rows[0]
		}
		if got.Rows[0] != first {
			t.Fatal("outer terminator affected the record")
		}
	}
	withCRLF, ok := convert(strings.NewReader(request(header + strings.ReplaceAll(body, "\n", "\r\n"))))
	if !ok || withCRLF.Rows[0].Digest == first.Digest || withCRLF.Rows[0].End != first.End+2 {
		t.Fatal("interior CRLF must affect the record")
	}
}

func TestLimits(t *testing.T) {
	wide := func(n int) string {
		h := "year,genre"
		for i := 2; i < n; i++ {
			h += fmt.Sprintf(",col%d", i)
		}
		return h + "\n2024,A" + strings.Repeat(",", n-2)
	}
	var tall strings.Builder
	tall.WriteString(header)
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&tall, "2024,G%d,\n", i)
	}
	base := header + "2024,A,"
	full := base + strings.Repeat("x", (256<<10)-len(base))
	name := strings.Repeat("é", 64)
	for _, tc := range []struct {
		text string
		n    int
	}{
		{full, 1}, {full + "x", 0}, {wide(64), 1}, {wide(65), 0},
		{tall.String(), 5000}, {tall.String() + "2024,G5001,\n", 0},
		{header + "2024," + name + ",", 1}, {header + "2024," + name + "a,", 0},
		{"genre,year\nA,2100\nA,1900\na,1900", 3},
	} {
		got, ok := convert(strings.NewReader(request(tc.text)))
		if ok != (tc.n > 0) || len(got.Rows) != tc.n || (ok && got.Rows[tc.n-1].Record != tc.n) {
			t.Fatalf("expected %d records for %d CSV bytes", tc.n, len(tc.text))
		}
	}
}

func TestRefusals(t *testing.T) {
	reject := func(input string, args ...string) {
		t.Helper()
		var out, stderr strings.Builder
		code := run(args, strings.NewReader(input), &out, &stderr)
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid annual locations\n" {
			t.Fatalf("exit %d, stdout bytes %d, stderr %q", code, out.Len(), stderr.String())
		}
	}
	reject(sample, "argument")
	for _, input := range []string{"", "null", "[]", "{}", sample[:len(sample)-1], sample + "{}", sample + strings.Repeat(" ", maxInput+1-len(sample))} {
		reject(input)
	}
	for _, change := range [][2]string{
		{`"schema"`, `"Schema"`},
		{`"annual_locations/v1"`, `"annual_locations/v2"`},
		{`"csv"`, `"extra":0,"csv"`},
		{`"csv"`, `"csv":"","\u0063sv"`},
		{`"year":"year",`, ""},
		{`"year":"year"`, `"year":"Year"`},
		{`"year":"year"`, `"year":"genre"`},
		{`"group":"genre"`, `"group":null`},
		{`"group":"genre"`, `"group":1`},
		{`"group":"genre"`, `"group":[]`},
		{`"group":"genre"`, `"group":"missing"`},
		{"A", `\ud800`}, {"A", `\udc00\ud800`}, {"A", "\xff"},
	} {
		reject(strings.Replace(sample, change[0], change[1], 1))
	}
	for _, csv := range []string{
		"", header, "\n" + header + "2024,A,5", header + "2024,A,5\n\n",
		header + "2024,A,5\r\n\r\n2025,A,5", header + "2024,A,5\n \n2025,A,5",
		header + "2024,A,\"a\nb\"\n\n2025,B,5", "year,genre,\n2024,A,x",
		"year,genre,year\n2024,A,2024", header + "2024,A", header + "2024,A,5,",
		header + "2024,\"A,5", header + "2024,A,5\r", header + "2024,A,5\n2024,\"A\",9",
	} {
		reject(request(csv))
	}
	for _, year := range []string{"", "1899", "2101", "24", "02024", "+2024", "2024.0", "２０２４", "2024 ", " 2024"} {
		reject(request(header + year + ",A,5"))
	}
	for _, group := range []string{"", " A", "A ", "\u00a0A", "A\u3000", "A\tB", "A\u0085B", "\"A\nB\""} {
		reject(request(header + "2024," + group + ",5"))
	}
}
