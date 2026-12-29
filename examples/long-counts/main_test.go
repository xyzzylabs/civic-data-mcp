package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"long_counts/v1","csv":"genre,metric,value\nA,sold,3\nA,capacity,4\n","group":"genre","indicator":"metric","value":"value","numerator":"sold","denominator":"capacity","ignore":["percent"],"labels":[{"raw":"A","group":"a"}]}`
const expected = `{"schema":"long_rows/v1","rows":[{"group":"a","yes":3,"total":4,"yes_record":1,"total_record":2}],"ignored":[]}` + "\n"
const header = "genre,metric,value\n"
const data = "A,sold,3\nA,capacity,4\n"

func request(csv string) string {
	s, _ := json.Marshal(csv)
	return strings.Replace(sample, `"genre,metric,value\nA,sold,3\nA,capacity,4\n"`, string(s), 1)
}

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid long counts\n" {
			t.Fatalf("refusal: exit %d, stdout bytes %d, stderr %q", code, out.Len(), stderr.String())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q, expected %q", code, out.String(), stderr.String(), want)
	}
}

func TestUnicodeAndOrdinals(t *testing.T) {
	check(t, sample, expected)
	// Visually similar raw labels remain distinct. Both a selected row and
	// an ignored row span multiple physical lines.
	input := `{"schema":"long_counts/v1",
		"csv":"量,区域,показатель,note\r\n\"one\r\n\r\ntwo\",É,доля,x\r\n0,E\u0301,лимит,\"x,\ny\"\r\n3,É,продано,x\r\n,E\u0301,доля,x\r\n0,E\u0301,продано,x\r\n4,É,лимит,x",
		"group":"区域","indicator":"показатель","value":"量",
		"numerator":"продано","denominator":"лимит","ignore":["доля"],
		"labels":[{"group":"z","raw":"E\u0301"},{"raw":"É","group":"a"}]}`
	check(t, input, `{"schema":"long_rows/v1","rows":[{"group":"z","yes":0,"total":0,"yes_record":5,"total_record":2},{"group":"a","yes":3,"total":4,"yes_record":3,"total_record":6}],"ignored":[1,4]}`+"\n")
	check(t, strings.ReplaceAll(sample, "A", `\ud83d\udfe2`), expected)
	check(t, strings.Replace(sample, `["percent"]`, "[]", 1), expected)
}

func TestPermutations(t *testing.T) {
	for _, order := range []string{"ynx", "yxn", "nyx", "nxy", "xyn", "xny"} {
		csv := "value,metric,genre\n"
		for _, k := range order {
			csv += map[rune]string{'y': "3,sold,A\n", 'n': "4,capacity,A\n", 'x': "75%,percent,A\n"}[k]
		}
		want := fmt.Sprintf(`{"schema":"long_rows/v1","rows":[{"group":"a","yes":3,"total":4,"yes_record":%d,"total_record":%d}],"ignored":[%d]}`+"\n",
			strings.IndexByte(order, 'y')+1, strings.IndexByte(order, 'n')+1, strings.IndexByte(order, 'x')+1)
		check(t, request(csv), want)
	}
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, expected)
	check(t, full+" ", "")

	base := header + data + "A,percent,"
	fullCSV := base + strings.Repeat("x", (256<<10)-len(base))
	check(t, request(fullCSV), strings.Replace(expected, "[]", "[3]", 1))
	check(t, request(fullCSV+"x"), "")

	table := header + data + strings.Repeat("A,percent,\n", 4998)
	got, ok := convert(strings.NewReader(request(table)))
	if !ok || len(got.Ignored) != 4998 || got.Ignored[0] != 3 || got.Ignored[4997] != 5000 {
		t.Fatal("wrong record limit or ignored ordinals")
	}
	check(t, request(table+"A,percent,\n"), "")

	wide := func(n int) string {
		h := "genre,metric,value"
		for i := 3; i < n; i++ {
			h += fmt.Sprintf(",col%d", i)
		}
		suffix := strings.Repeat(",", n-3) + "\n"
		return request(h + "\nA,sold,3" + suffix + "A,capacity,4" + suffix)
	}
	check(t, wide(64), expected)
	check(t, wide(65), "")

	raw := strings.Repeat("é", 64)
	check(t, strings.ReplaceAll(sample, "A", raw), expected)
	check(t, strings.ReplaceAll(sample, "A", raw+"x"), "")
	id := strings.Repeat("b", 64)
	check(t, strings.Replace(sample, `"a"`, `"`+id+`"`, 1), strings.Replace(expected, `"a"`, `"`+id+`"`, 1))
	check(t, strings.Replace(sample, `"a"`, `"`+id+`x"`, 1), "")
	check(t, request(header+"A,sold,1000000\nA,capacity,1000000"), strings.NewReplacer(`"yes":3`, `"yes":1000000`, `"total":4`, `"total":1000000`).Replace(expected))
}

func TestListBounds(t *testing.T) {
	ignore := func(n int) string {
		names := make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf(`"i%d"`, i)
		}
		return strings.Replace(sample, `["percent"]`, "["+strings.Join(names, ",")+"]", 1)
	}
	check(t, ignore(32), expected)
	check(t, ignore(33), "")

	groups := func(n int) string {
		labels := make([]string, n)
		csv := header
		for i := range labels {
			labels[i] = fmt.Sprintf(`{"raw":"G%d","group":"g%d"}`, i, i)
			csv += fmt.Sprintf("G%d,sold,0\nG%d,capacity,0\n", i, i)
		}
		return strings.Replace(request(csv), `{"raw":"A","group":"a"}`, strings.Join(labels, ","), 1)
	}
	got, ok := convert(strings.NewReader(groups(128)))
	if !ok || len(got.Rows) != 128 || got.Rows[127].TotalRecord != 256 {
		t.Fatal("expected 128 groups")
	}
	check(t, groups(129), "")
}

func TestRefusals(t *testing.T) {
	check(t, sample, "", "unexpected")
	for _, input := range []string{"", "null", "[]", "{}", sample[:len(sample)-1], sample + "{}", sample + "\xff"} {
		check(t, input, "")
	}
	for _, change := range [][2]string{
		{`"schema"`, `"Schema"`},
		{`"long_counts/v1"`, `"long_counts/v2"`},
		{`"csv"`, `"extra":0,"csv"`},
		{`"csv"`, `"csv":"","\u0063sv"`},
		{`"group":"genre",`, ""},
		{`"indicator":"metric"`, `"indicator":"genre"`},
		{`"value":"value"`, `"value":"metric"`},
		{`"value":"value"`, `"value":"missing"`},
		{`"numerator":"sold"`, `"numerator":"capacity"`},
		{`"numerator":"sold"`, `"numerator":null`},
		{`"denominator":"capacity"`, `"denominator":1`},
		{`"ignore":["percent"],`, ""},
		{`["percent"]`, `["percent","percent"]`},
		{`["percent"]`, `["sold"]`},
		{`["percent"]`, `["capacity"]`},
		{`["percent"]`, `[""]`},
		{`["percent"]`, `["\u00a0percent"]`},
		{`["percent"]`, `["per\tcent"]`},
		{`["percent"]`, `["\ud800"]`},
		{`["percent"]`, `[null]`},
		{`["percent"]`, `null`},
		{`[{"raw":"A","group":"a"}]`, `[]`},
		{`"raw":"A"`, `"raw":"A","r\u0061w":"A"`},
		{`"raw":"A"`, `"raw":"A","extra":false`},
		{`"raw":"A",`, ""},
		{`"raw":"A"`, `"raw":null`},
		{`"raw":"A"`, `"Raw":"A"`},
		{`"raw":"A"`, `"raw":"A "`},
		{`"group":"a"`, `"group":"é"`},
		{`"group":"a"`, `"group":"_a"`},
		{`"group":"a"`, `"group":"a"},{"raw":"A","group":"b"`},
		{`"group":"a"`, `"group":"a"},{"raw":"B","group":"b"`},
	} {
		check(t, strings.Replace(sample, change[0], change[1], 1), "")
	}
	twoGroups := request(header + data + "B,sold,1\nB,capacity,2\n")
	check(t, strings.Replace(twoGroups, `"group":"a"`, `"group":"a"},{"raw":"B","group":"a"`, 1), "")
	for _, csv := range []string{
		"", header, "\n" + header + data, header + "\n" + data, header + data + "\r\n", header + data + "\n",
		"genre,metric,value,value\nA,sold,3,x\nA,capacity,4,x\n",
		"genre,metric,value, bad\nA,sold,3,x\nA,capacity,4,x\n",
		header + "A,sold,3,\nA,capacity,4", header + "A,sold,3\nA,capacity",
		header + "A,sold,3\nA,capacity,\"4", header + "A,sold,3\n", header + "A,capacity,4\n",
		header + "A,percent,0\n", header + data + "B,percent,0\n", header + data + "A,other,1\n",
		header + data + "A,sold,3\n", header + data + "A,capacity,5\n",
		header + "A,sold,1\nA,capacity,0\n", header + "A,sold,\nA,capacity,4\n",
	} {
		check(t, request(csv), "")
	}
	for _, n := range []string{"", "-0", "-1", "+1", "01", " 1", "1 ", "1.0", "1e2", "١", "1000001", "9999999999999999999"} {
		check(t, request(header+"A,sold,0\nA,capacity,"+n+"\n"), "")
	}
}
