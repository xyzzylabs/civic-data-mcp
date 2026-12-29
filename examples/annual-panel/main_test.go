package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"annual_panel/v1","csv":"year,g,metric,v\n2025,A,qty,4\n2025,B,qty,\n","year":"year","group":"g","metric":"metric","value":"v","select":["qty","rooms"]}`
const expected = `{"schema":"annual_panel_result/v1","rows":[{"year":2025,"group":"A","values":[4,null],"records":[1,0]},{"year":2025,"group":"B","values":[null,null],"records":[2,0]}],"ignored":[]}` + "\n"
const header = "year,g,metric,v\n"

func request(csv string) string {
	s, _ := json.Marshal(csv)
	return strings.Replace(sample, `"year,g,metric,v\n2025,A,qty,4\n2025,B,qty,\n"`, string(s), 1)
}

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid annual panel\n" {
			t.Fatalf("refusal: exit %d, stdout bytes %d, stderr %q", code, out.Len(), stderr.String())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q, expected %q", code, out.String(), stderr.String(), want)
	}
}

func TestEmptyAbsentAndZero(t *testing.T) {
	check(t, sample, expected)
	input := request(header + "2025,B,rooms,0\n2025,A,qty,4\n2025,B,qty,\"\"\n2024,B,qty,1000000000")
	check(t, input, `{"schema":"annual_panel_result/v1","rows":[{"year":2024,"group":"B","values":[1000000000,null],"records":[4,0]},{"year":2025,"group":"A","values":[4,null],"records":[2,0]},{"year":2025,"group":"B","values":[null,0],"records":[3,1]}],"ignored":[]}`+"\n")
}

func TestUnicodeOrderAndLogicalRecords(t *testing.T) {
	input := `{"schema":"annual_panel/v1","select":["量","á"],"group":"g","value":"v","year":"年","metric":"m",
		"csv":"m,v,g,年,other\r\nnote,\"one\r\n\r\n\"\"two\"\"\",É,2100,\r\ná,9,A,2100,\"x,\ny\"\r\n量,1,A,2100,\r\ná,,東京,1900,\r\npercent,75%,A,2100,\r\n量,2,a,2100,"}`
	check(t, input, `{"schema":"annual_panel_result/v1","rows":[{"year":1900,"group":"東京","values":[null,null],"records":[0,4]},{"year":2100,"group":"A","values":[1,9],"records":[3,2]},{"year":2100,"group":"a","values":[2,null],"records":[6,0]},{"year":2100,"group":"É","values":[null,null],"records":[0,0]}],"ignored":[1,5]}`+"\n")
}

func TestAllIgnored(t *testing.T) {
	input := request(header + "2025,B,QTY,not numeric\n2025,A,note,\"a,b\"\n2025,B,other,")
	check(t, input, `{"schema":"annual_panel_result/v1","rows":[{"year":2025,"group":"A","values":[null,null],"records":[0,0]},{"year":2025,"group":"B","values":[null,null],"records":[0,0]}],"ignored":[1,2,3]}`+"\n")
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, expected)
	check(t, full+" ", "")

	base := header + "2025,A,note,"
	csv := base + strings.Repeat("x", (256<<10)-len(base))
	check(t, request(csv), `{"schema":"annual_panel_result/v1","rows":[{"year":2025,"group":"A","values":[null,null],"records":[0,0]}],"ignored":[1]}`+"\n")
	check(t, request(csv+"x"), "")

	name := strings.Repeat("é", 64)
	check(t, strings.ReplaceAll(sample, "qty", name), expected)
	check(t, strings.ReplaceAll(sample, "qty", name+"a"), "")
	check(t, strings.ReplaceAll(sample, "B", name), strings.ReplaceAll(expected, "B", name))
	check(t, strings.ReplaceAll(sample, "B", name+"a"), "")

	wide := func(n int) string {
		h := "year,g,metric,v"
		for i := 4; i < n; i++ {
			h += fmt.Sprintf(",col%d", i)
		}
		suffix := strings.Repeat(",", n-4) + "\n"
		return request(h + "\n2025,A,qty,4" + suffix + "2025,B,qty," + suffix)
	}
	check(t, wide(64), expected)
	check(t, wide(65), "")

	var tall strings.Builder
	tall.WriteString(header)
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&tall, "2025,G%04d,qty,0\n", i)
	}
	input := func(n int) string {
		names := make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf(`"m%d"`, i)
		}
		names[n-1] = `"qty"`
		return strings.Replace(request(tall.String()), `["qty","rooms"]`, "["+strings.Join(names, ",")+"]", 1)
	}
	for _, n := range []int{1, 16} {
		got, ok := convert(strings.NewReader(input(n)))
		if !ok || len(got.Rows) != 5000 || len(got.Rows[4999].Records) != n || got.Rows[4999].Records[n-1] != 5000 {
			t.Fatalf("expected 5000 rows with %d metrics", n)
		}
	}
	check(t, input(17), "")
	check(t, request(tall.String()+"2025,new,other,\n"), "")
}

func TestRefusals(t *testing.T) {
	check(t, sample, "", "argument")
	for _, input := range []string{"", "null", "[]", "{}", sample[:len(sample)-1], sample + "{}", sample + "\xff"} {
		check(t, input, "")
	}
	for _, change := range [][2]string{
		{`"schema"`, `"Schema"`},
		{`"annual_panel/v1"`, `"annual_panel/v2"`},
		{`"csv"`, `"other":0,"csv"`},
		{`"csv"`, `"csv":"","\u0063sv"`},
		{`"year":"year",`, ""},
		{`"year":"year"`, `"year":"Year"`},
		{`"year":"year"`, `"year":"g"`},
		{`"value":"v"`, `"value":"metric"`},
		{`"value":"v"`, `"value":null`},
		{`"group":"g"`, `"group":1`},
		{`"metric":"metric"`, `"metric":"missing"`},
		{`,"select":["qty","rooms"]`, ""},
		{`["qty","rooms"]`, `null`},
		{`["qty","rooms"]`, `"qty"`},
		{`["qty","rooms"]`, `[]`},
		{`["qty","rooms"]`, `[null]`},
		{`["qty","rooms"]`, `[""]`},
		{`["qty","rooms"]`, `["qty","q\u0074y"]`},
		{`["qty","rooms"]`, `["\u00a0qty"]`},
		{`["qty","rooms"]`, `["a\tb"]`},
		{"A", `\ud800`}, {"A", `\udc00\ud800`},
	} {
		check(t, strings.Replace(sample, change[0], change[1], 1), "")
	}
	for _, csv := range []string{
		"", header, "\n" + header + "2024,A,qty,1", header + "2024,A,qty,\n\n",
		header + "2024,A,qty,1\r\n\r\n2025,A,qty,1",
		"year,g,metric,v,\n2024,A,m,3,x", "year,g,metric,v,g\n2024,A,m,3,A",
		header + "2024,A,qty", header + "2024,A,qty,5,", header + "2024,A,note,\"x",
		header + "2024,A,qty,1\n2024,\"A\",qty,1", header + "2024,A,qty,\n2024,A,qty,0",
		header + "2024,A,note,x\n2024,A,note,y",
	} {
		check(t, request(csv), "")
	}
	for _, year := range []string{"", "1899", "2101", "24", "02024", "+2024", "２０２４", "2024 ", " 2024"} {
		check(t, request(header+year+",A,ignored,x"), "")
	}
	for _, name := range []string{"", " A", "A ", "\u00a0A", "A\u3000", "A\tB", "A\u0085B", "\"A\nB\"", strings.Repeat("é", 65)} {
		check(t, request(header+"2024,"+name+",ignored,x"), "")
		check(t, request(header+"2024,A,"+name+",x"), "")
	}
	for _, value := range []string{" ", "null", "-1", "-0", "+1", "01", " 1", "1 ", "1.0", "1e2", "١", "1000000001", "99999999999999999999"} {
		check(t, request(header+"2024,A,qty,0\n2024,A,rooms,"+value), "")
	}
}
