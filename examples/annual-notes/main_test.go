package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"annual_notes/v1","csv":"year,genre,note\n2024,A,5\n","year":"year","group":"genre","note":"note"}`
const expected = `{"schema":"note_rows/v1","rows":[{"record":1,"year":2024,"group":"A","note":"5"}]}` + "\n"
const header = "year,genre,note\n"

func request(csv string) string {
	s, _ := json.Marshal(csv)
	return strings.Replace(sample, `"year,genre,note\n2024,A,5\n"`, string(s), 1)
}

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid annual notes\n" {
			t.Fatalf("refusal: exit %d, stdout bytes %d, stderr %q", code, out.Len(), stderr.String())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q, expected %q", code, out.String(), stderr.String(), want)
	}
}

func TestMissingAndLiteralText(t *testing.T) {
	check(t, sample, expected)
	check(t, request(header+"2024,A,\n2022,A,0\n2024,B,\"\"\n2023,A,null\n2025,A,  unchanged  "),
		`{"schema":"note_rows/v1","rows":[{"record":1,"year":2024,"group":"A","note":null},{"record":2,"year":2022,"group":"A","note":"0"},{"record":3,"year":2024,"group":"B","note":null},{"record":4,"year":2023,"group":"A","note":"null"},{"record":5,"year":2025,"group":"A","note":"  unchanged  "}]}`+"\n")
}

func TestUnicodeAndQuotedRecords(t *testing.T) {
	// A multiline cell in an unselected column still belongs to one record.
	input := `{"note":"注","year":"year","group":"group,name","schema":"annual_notes/v1",
		"csv":"注,other,\"group,name\",year\r\n\" Résumé, \"\"new\"\" \",\"a,\r\n\r\nb\",\"É, A\",2024\r\n変更,,東京,1900\r\n\ud83d\udfe2,,東京,2100"}`
	check(t, input, `{"schema":"note_rows/v1","rows":[{"record":1,"year":2024,"group":"É, A","note":" Résumé, \"new\" "},{"record":2,"year":1900,"group":"東京","note":"変更"},{"record":3,"year":2100,"group":"東京","note":"🟢"}]}`+"\n")
}

func TestMultilineNotes(t *testing.T) {
	const csv = "year,genre,note\n2024,A,\"First line\n\nSecond \"\"part\"\"\"\n2025,B,\n"
	const want = `{"schema":"note_rows/v1","rows":[{"record":1,"year":2024,"group":"A","note":"First line\n\nSecond \"part\""},{"record":2,"year":2025,"group":"B","note":null}]}` + "\n"
	check(t, request(csv), want)
	check(t, request(strings.ReplaceAll(csv, "\n", "\r\n")), want)
	check(t, request(header+"2024,A,\"\n  middle  \n\"\n"),
		strings.Replace(expected, `"5"`, `"\n  middle  \n"`, 1))

	// A CRLF pair uses one byte after CSV decoding.
	prefix := strings.Repeat("é", 511)
	check(t, request(header+"2024,A,\""+prefix+"\r\nx\"\n"),
		strings.Replace(expected, `"5"`, `"`+prefix+`\nx"`, 1))
	check(t, request(header+"2024,A,\""+prefix+"\r\nxy\"\n"), "")
}

func TestExactGroupsAndDuplicates(t *testing.T) {
	check(t, request(header+"2024,É,\n2024,é,\n2024,e\u0301,"),
		`{"schema":"note_rows/v1","rows":[{"record":1,"year":2024,"group":"É","note":null},{"record":2,"year":2024,"group":"é","note":null},{"record":3,"year":2024,"group":"e`+"\u0301"+`","note":null}]}`+"\n")
	for _, duplicate := range []string{"2024,A,5", "2024,\"A\",different", "2024,A,"} {
		check(t, request(header+"2024,A,5\n2023,A,9\n"+duplicate), "")
	}
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, expected)
	check(t, full+" ", "")

	base := "year,genre,note,other\n2024,A,5,"
	csv := base + strings.Repeat("x", (256<<10)-len(base))
	check(t, request(csv), expected)
	check(t, request(csv+"x"), "")

	name := strings.Repeat("é", 64)
	check(t, request(header+"2024,"+name+",5"), strings.Replace(expected, "A", name, 1))
	check(t, request(header+"2024,"+name+"a,5"), "")

	note := strings.Repeat("é", 512)
	check(t, request(header+"2024,A,"+note), strings.Replace(expected, `"5"`, `"`+note+`"`, 1))
	check(t, request(header+"2024,A,"+note+" "), "")

	wide := func(n int) string {
		h := "year,genre,note"
		for i := 3; i < n; i++ {
			h += fmt.Sprintf(",col%d", i)
		}
		return request(h + "\n2024,A,5" + strings.Repeat(",", n-3))
	}
	check(t, wide(64), expected)
	check(t, wide(65), "")

	var tall strings.Builder
	tall.WriteString(header)
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&tall, "2024,G%d,0\n", i)
	}
	got, ok := convert(strings.NewReader(request(tall.String())))
	if !ok || len(got.Rows) != 5000 || got.Rows[4999].Record != 5000 || got.Rows[4999].Group != "G5000" {
		t.Fatal("expected 5000 logical records")
	}
	check(t, request(tall.String()+"2024,G5001,0\n"), "")
}

func TestRefusals(t *testing.T) {
	check(t, sample, "", "unexpected")
	for _, input := range []string{"", "null", "[]", "{}", sample[:len(sample)-1], sample + "{}", sample + "\xff"} {
		check(t, input, "")
	}
	for _, change := range [][2]string{
		{`"schema"`, `"Schema"`},
		{`"annual_notes/v1"`, `"annual_notes/v2"`},
		{`"csv"`, `"extra":0,"csv"`},
		{`"csv"`, `"csv":"","\u0063sv"`},
		{`"year":"year",`, ""},
		{`"year":"year"`, `"year":"Year"`},
		{`"year":"year"`, `"year":"genre"`},
		{`"note":"note"`, `"note":"genre"`},
		{`"note":"note"`, `"note":"year"`},
		{`"note":"note"`, `"note":null`},
		{`"note":"note"`, `"note":5`},
		{`"group":"genre"`, `"group":[]`},
		{`"group":"genre"`, `"group":"missing"`},
		{"A", `\ud800`},
		{"A", `\udc00\ud800`},
	} {
		check(t, strings.Replace(sample, change[0], change[1], 1), "")
	}
	for _, csv := range []string{
		"", header, "\n" + header + "2024,A,5", header + "2024,A,5\n\n",
		header + "2024,A,5\r\n\r\n2025,A,5", header + "2024,A,5\n \n2025,A,5",
		"year,genre,note,\n2024,A,5,x", "year,genre,note,year\n2024,A,5,2024",
		header + "2024,A", header + "2024,A,5,", header + "2024,\"A,5", header + "2024,A,5\r",
	} {
		check(t, request(csv), "")
	}
	for _, year := range []string{"", "1899", "2101", "24", "02024", "+2024", "2024.0", "2023-24", "２０２４", "2024 ", " 2024"} {
		check(t, request(header+year+",A,5"), "")
	}
	for _, group := range []string{"", " A", "A ", "\u00a0A", "A\u3000", "A\tB", "A\u0085B", "\"A\nB\""} {
		check(t, request(header+"2024,"+group+",5"), "")
	}
	for _, note := range []string{" ", "\"   \"", "\u00a0\u3000", "a\tb", "\"\n\"", "\" \r\n  \"", "\"a\rb\"", "\"a\n\tb\"", "a\rb", "a\x00b", "a\x7fb", "a\u0085b"} {
		check(t, request(header+"2024,A,ok\n2025,B,"+note+"\n"), "")
	}
	check(t, strings.Replace(sample, ",5", ",\xff", 1), "")
}
