package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const sample = `{"schema":"count_table/v1","csv":"arm,x,n,kind\nA,0,3,t\n","group":"arm","numerator":"x","denominator":"n","filter":{"column":"kind","value":"t"}}`
const sampleOutput = `{"schema":"count_rows/v1","rows":[{"group":"A","yes":0,"total":3}]}` + "\n"
const emptyOutput = `{"schema":"count_rows/v1","rows":[]}` + "\n"

func request(csv string) string {
	data, _ := json.Marshal(csv)
	return strings.Replace(sample, `"arm,x,n,kind\nA,0,3,t\n"`, string(data), 1)
}

func check(t *testing.T, input, want string, args ...string) {
	t.Helper()
	var out, stderr strings.Builder
	code := run(args, strings.NewReader(input), &out, &stderr)
	if want == "" {
		if code != 1 || out.Len() != 0 || stderr.String() != "invalid count table\n" {
			t.Fatalf("refusal: exit %d, stdout bytes %d, stderr %q", code, out.Len(), stderr.String())
		}
		return
	}
	if code != 0 || out.String() != want || stderr.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q, expected %q", code, out.String(), stderr.String(), want)
	}
}

func TestProjection(t *testing.T) {
	check(t, sample, sampleOutput)
	check(t, request("arm,x,n,kind\nA,0,3,T\nA,0,3,t2\nA,0,3, t"), emptyOutput)
	check(t, request("kind,n,x,arm,note\r\nt,3,\"0\",A,\"first,\r\n\r\nlast\"\r\n"), sampleOutput)
	check(t, request("arm,x,n,kind\nZ,0,0,t\nA,1,1,s\nB,3,3,t\nZ,1,2,t"),
		`{"schema":"count_rows/v1","rows":[{"group":"Z","yes":0,"total":0},{"group":"B","yes":3,"total":3},{"group":"Z","yes":1,"total":2}]}`+"\n")
	unfiltered := strings.Replace(request("n,arm,x\n1000000,1.a-b_c,1000000\n0,B,0\n"),
		`"column":"kind","value":"t"`, `"column":"","value":""`, 1)
	check(t, unfiltered, `{"schema":"count_rows/v1","rows":[{"group":"1.a-b_c","yes":1000000,"total":1000000},{"group":"B","yes":0,"total":0}]}`+"\n")
}

func TestLimits(t *testing.T) {
	full := sample + strings.Repeat(" ", maxInput-len(sample))
	check(t, full, sampleOutput)
	check(t, full+" ", "")

	table := "arm,x,n,kind\n" + strings.Repeat("A,1,1,s\n", 4999) + "A,0,3,t\n"
	check(t, request(table), sampleOutput)
	check(t, request(table+"A,0,0,s\n"), "")

	header, row := "arm,x,n,kind", "A,0,3,t"
	for i := 4; i < 64; i++ {
		header += fmt.Sprintf(",col%d", i)
		row += ","
	}
	check(t, request(header+"\n"+row), sampleOutput)
	check(t, request(header+",more\n"+row+","), "")

	name := strings.Repeat("A", 64)
	check(t, request("arm,x,n,kind\n"+name+",0,3,t\n"), strings.Replace(sampleOutput, `"A"`, `"`+name+`"`, 1))
	check(t, request("arm,x,n,kind\n"+name+"A,0,3,t\n"), "")
}

func TestRefusals(t *testing.T) {
	check(t, sample, "", "argument")
	for _, input := range []string{"", "null", "[]", "{}", sample[:len(sample)-1], sample + "{}", sample + "\xff"} {
		check(t, input, "")
	}
	for _, change := range [][2]string{
		{`"schema"`, `"Schema"`},
		{`"count_table/v1"`, `"count_table/v2"`},
		{`"csv"`, `"unknown":0,"csv"`},
		{`"csv"`, `"csv":"","\u0063sv"`},
		{`"group":"arm",`, ""},
		{`"group":"arm"`, `"group":null`},
		{`"group":"arm"`, `"group":"Arm"`},
		{`"numerator":"x"`, `"numerator":"arm"`},
		{`"numerator":"x"`, `"numerator":1`},
		{`"denominator":"n"`, `"denominator":"x"`},
		{`"filter"`, `"Filter"`},
		{`"filter"`, `"filter":{},"filter"`},
		{`"column":"kind"`, `"column":"n"`},
		{`"column":"kind"`, `"column":"missing"`},
		{`"column":"kind"`, `"column":""`},
		{`"value":"t"`, `"value":""`},
		{`"value":"t"`, `"value":"_t"`},
		{`"value":"t"`, `"value":"t","value":"t"`},
		{`"value":"t"`, `"value":"t","other":false`},
		{`"value":"t"`, `"value":null`},
		{`"value":"t"`, `"Value":"t"`},
		{`,"value":"t"`, ""},
		{`{"column":"kind","value":"t"}`, "null"},
	} {
		t.Run(change[1], func(t *testing.T) {
			check(t, strings.Replace(sample, change[0], change[1], 1), "")
		})
	}
	for _, csv := range []string{
		"", "arm,x,n,kind\n", "\narm,x,n,kind\nA,0,3,t",
		"arm,x,n,kind,x\nA,0,3,t,4", "arm,x,n,kind,\nA,0,3,t,",
		"arm,x,n,kind,not valid\nA,0,3,t,r", "arm,x,n,kind\nA,0,3",
		"arm,x,n,kind\nA,0,3,t,", "arm,x,n,kind\nA,0,3,\"t",
		"arm,x,n,kind\n\nA,0,3,t", "arm,x,n,kind\r\nA,0,3,t\r\n\r\n",
		"arm,x,n,kind\nA,0,3,t\n\nB,1,1,s", "arm,x,n,kind\nA,0,3,t\n\n",
	} {
		check(t, request(csv), "")
	}
	// A later nonmatching record must invalidate the entire request.
	for _, bad := range []string{",0,3", "-B,1,2", "A B,0,0", "B,,1", "B,0,", "B,4,3",
		"B,+1,2", "B,-0,2", "B,01,3", "B,0,03", "B,1.0,2", "B,0,1e2", "B,0, 3",
		"B,1 ,2", "B,0,1000001", "B,1000001,1000001", "B,0,999999999999999999999"} {
		check(t, request("arm,x,n,kind\nA,0,3,t\n"+bad+",s\n"), "")
	}
}
