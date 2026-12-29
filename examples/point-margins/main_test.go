package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sample = `{"schema":"point_margin_query/v1","radius_m":100,"margin_m":10,"origins":[{"id":"o","lat":0,"lon":0}],"targets":[{"id":"a","lat":0,"lon":0.000944287686214667},{"id":"b","lat":0,"lon":0.0009892537665106035}]}`

func TestPointMargins(t *testing.T) {
	// Use the actual public command and protocol. No geometry implementation in the wrapper.
	bin := filepath.Join(t.TempDir(), "point-neighbours")
	build := exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath", "-o", bin, "../point-neighbours")
	if log, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, log)
	}
	origins := []string{`{"id":"c","lat":0,"lon":3}`, `{"id":"a","lat":0,"lon":0}`, `{"id":"b","lat":0,"lon":1}`}
	targets := []string{
		`{"id":"right","lat":0,"lon":0.0008993216059187306}`,
		`{"id":"left","lat":0,"lon":-0.0008993216059187306}`,
		`{"id":"inside","lat":0,"lon":0.0004496608029593653}`,
		`{"id":"edge_z","lat":0,"lon":0.0009892537665106035}`,
		`{"id":"edge_a","lat":0,"lon":-0.0009892537665106035}`,
		`{"id":"beyond","lat":0,"lon":0.0009892627597266627}`,
		`{"id":"outside","lat":0,"lon":1.0009442876862147}`,
		`{"id":"far","lat":0,"lon":3.0011241520073984}`,
	}
	request := func() string {
		return fmt.Sprintf(`{"schema":"point_margin_query/v1","radius_m":100,"margin_m":10,"origins":[%s],"targets":[%s]}`,
			strings.Join(origins, ","), strings.Join(targets, ",")) + "\n"
	}
	first := request()
	slices.Reverse(origins)
	slices.Reverse(targets)
	var out bytes.Buffer
	if err := run([]string{bin}, strings.NewReader(first+request()), &out); err != nil {
		t.Fatal(err)
	}
	want := result{"point_margins/v1", 100, 10, []row{
		{"a", "inside", 50000, -50000, []candidate{
			{"inside", 50000, -50000}, {"left", 100000, 0}, {"right", 100000, 0},
			{"edge_a", 110000, 10000}, {"edge_z", 110000, 10000},
		}},
		{"b", "outside", 105000, 5000, []candidate{{"outside", 105000, 5000}}},
		{"c", "far", 125000, 25000, []candidate{}},
	}}
	raw, err := json.Marshal(want)
	if err != nil || out.String() != strings.Repeat(string(raw)+"\n", 2) {
		t.Fatalf("unexpected or order-dependent result: %v %s", err, out.String())
	}
}

func TestRefusals(t *testing.T) {
	for from, replacements := range map[string][]string{
		`"radius_m":100`:               {`"radius_m":0`, `"radius_m":9991`, `"radius_m":true`, `"radius_m":1.5`},
		`"margin_m":10,`:               {"", `"margin_m":null,`, `"margin_m":-1,`, `"margin_m":1001,`, `"margin_m":"10",`, `"margin_m":10,"path":"x",`, `"margin_m":10,"margin\u005fm":1,`},
		`"id":"b"`:                     {`"id":"a"`, `"id":"a/b"`, `"id":"b","cmd":"x"`, `"ID":"b"`},
		`"lat":0`:                      {`"lat":null`, `"lat":91`, `"lat":1e999`, `"lat":0,"lat":1`},
		`"point_margin_query/v1"`:      {`"point_query/v1"`},
		`[{"id":"o","lat":0,"lon":0}]`: {"[]", "null", "[null]"},
	} {
		for _, replacement := range replacements {
			if _, err := parse([]byte(strings.Replace(sample, from, replacement, 1))); err == nil {
				t.Fatalf("accepted replacement %q", replacement)
			}
		}
	}
	for _, input := range []string{sample + sample, sample + " null", strings.Repeat(" ", maxInput+1)} {
		if _, err := parse([]byte(input)); err == nil {
			t.Fatal("accepted invalid framing or size")
		}
	}
	for _, args := range [][]string{nil, {"relative"}, {"a", "b"}} {
		var out bytes.Buffer
		if run(args, strings.NewReader(sample), &out) == nil || out.Len() != 0 {
			t.Fatal("accepted invalid invocation")
		}
	}
}

func TestChildResponses(t *testing.T) {
	q, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	const valid = `{"schema":"point_matches/v1","rows":[{"id":"o","nearest":"a","distance_mm":105000,"matches":[{"id":"a","distance_mm":105000},{"id":"b","distance_mm":110000}]}]}` + "\n"
	if _, err := margins(q, []byte(valid)); err != nil {
		t.Fatal(err)
	}
	reject := func(raw string) {
		t.Helper()
		if _, err := margins(q, []byte(raw)); err == nil {
			t.Fatalf("accepted invalid reply %q", raw)
		}
	}
	for _, bad := range []string{"", valid[:len(valid)-1], valid[:len(valid)-6] + "\n", valid + valid, `{"schema":"point_matches/v1","rows":[]}` + "\n"} {
		reject(bad)
	}
	for from, replacements := range map[string][]string{
		`"point_matches/v1"`:   {`"point_query/v1"`},
		`"id":"o"`:             {`"id":"x"`, `"id":"o","unknown":0`},
		`"nearest":"a"`:        {`"nearest":"b"`, `"nearest":"x"`, `"nearest":"a","nearest":"a"`},
		`"distance_mm":105000`: {`"distance_mm":105001`, `"distance_mm":null`, `"distance_mm":-1`},
		`"id":"b"`:             {`"id":"a"`, `"id":"x"`},
		"110000":               {"110001", "104999", "-1", "1.5"},
		`[{"id":"a","distance_mm":105000},{"id":"b","distance_mm":110000}]`: {"[]", "null"},
	} {
		for _, replacement := range replacements {
			reject(strings.Replace(valid, from, replacement, 1))
		}
	}
}

func TestCaptureLimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := capture{limit: 3, cancel: cancel}
	if n, err := c.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatal("at limit")
	}
	if n, err := c.Write([]byte("x")); n != 0 || err == nil || ctx.Err() == nil || c.data.Len() != 3 {
		t.Fatal("overflow should cancel without appending")
	}
}
