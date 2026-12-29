package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"annual_table/v1","csv":"year,genre,count\n2024,A,5\n","year":"year","group":"genre","count":"count"}`
const expected = `{"schema":"annual_rows/v1","rows":[{"year":2024,"group":"A","count":5,"record":1}]}` + "\n"
const header = "year,genre,count\n"

func request(csv string) string {
	s, _ := json.Marshal(csv)
	return strings.Replace(sample, `"year,genre,count\n2024,A,5\n"`, string(s), 1)
}

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid annual table\n" {
			t.Fatalf("refusal: exit %d, stdout bytes %d, stderr %q", code, out.Len(), stderr.String())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q, expected %q", code, out.String(), stderr.String(), want)
	}
}

func TestQuotedRecords(t *testing.T) {
	check(t, sample, expected)
	input := `{"count":"量","year":"year","group":"group,name","schema":"annual_table/v1",
		"csv":"量,note,\"group,name\",year\r\n\"5\",\"a,\r\n\r\nb\",\"É, \"\"A\"\"\",2024\r\n0,,東京,1900\r\n1000000000,,東京,2100"}`
	check(t, input, `{"schema":"annual_rows/v1","rows":[{"year":2024,"group":"É, \"A\"","count":5,"record":1},{"year":1900,"group":"東京","count":0,"record":2},{"year":2100,"group":"東京","count":1000000000,"record":3}]}`+"\n")
}

func TestMissingAndZero(t *testing.T) {
	check(t, request(header+"2024,A,\n2022,A,0\n2024,B,\"\"\n2023,A,"),
		`{"schema":"annual_rows/v1","rows":[{"year":2024,"group":"A","count":null,"record":1},{"year":2022,"group":"A","count":0,"record":2},{"year":2024,"group":"B","count":null,"record":3},{"year":2023,"group":"A","count":null,"record":4}]}`+"\n")
}

func TestExactGroups(t *testing.T) {
	// Case and Unicode normalization are significant within a year.
	check(t, request(header+"2024,É,1\n2024,é,2\n2024,e\u0301,3"),
		`{"schema":"annual_rows/v1","rows":[{"year":2024,"group":"É","count":1,"record":1},{"year":2024,"group":"é","count":2,"record":2},{"year":2024,"group":"e`+"\u0301"+`","count":3,"record":3}]}`+"\n")
	check(t, strings.Replace(sample, "A", `\ud83d\udfe2`, 1), strings.Replace(expected, "A", "🟢", 1))
	for _, duplicate := range []string{"2024,A,5", "2024,\"A\",9", "2024,A,"} {
		check(t, request(header+"2024,A,5\n2023,A,9\n"+duplicate), "")
	}
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, expected)
	check(t, full+" ", "")

	base := "year,genre,count,note\n2024,A,5,"
	csv := base + strings.Repeat("x", (256<<10)-len(base))
	check(t, request(csv), expected)
	check(t, request(csv+"x"), "")

	name := strings.Repeat("é", 64)
	check(t, request(header+"2024,"+name+",5"), strings.Replace(expected, "A", name, 1))
	check(t, request(header+"2024,"+name+"a,5"), "")

	wide := func(n int) string {
		h := "year,genre,count"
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
		{`"annual_table/v1"`, `"annual_table/v2"`},
		{`"csv"`, `"extra":0,"csv"`},
		{`"csv"`, `"csv":"","\u0063sv"`},
		{`"year":"year",`, ""},
		{`"year":"year"`, `"year":"Year"`},
		{`"year":"year"`, `"year":"genre"`},
		{`"count":"count"`, `"count":"genre"`},
		{`"count":"count"`, `"count":"year"`},
		{`"count":"count"`, `"count":null`},
		{`"count":"count"`, `"count":5`},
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
		"year,genre,count,\n2024,A,5,x", "year,genre,count,year\n2024,A,5,2024",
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
	for _, count := range []string{" ", "null", "NA", "-1", "-0", "+1", "01", " 1", "1 ", "1.0", "1e2", "١", "1000000001", "99999999999999999999"} {
		check(t, request(header+"2024,A,"+count+"\n"), "")
	}
}
