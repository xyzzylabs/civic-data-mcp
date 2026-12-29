package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const sample = `{"schema":"point_query/v1","radius_m":150,"origins":[{"id":"a","lat":0,"lon":0}],"targets":[{"id":"b","lat":0,"lon":0.001}]}`
const reply = `{"schema":"point_matches/v1","rows":[{"id":"a","nearest":"b","distance_mm":111195,"matches":[{"id":"b","distance_mm":111195}]}]}`

func TestP6(t *testing.T) {
	// The physically closer z ties a after rounding. The layers can share IDs.
	input := `{"targets":[{"id":"z","lon":0.001,"lat":0},{"id":"a","lat":0,"lon":0.001000001},{"id":"b","lat":0,"lon":0.001}],"origins":[{"id":"z","lat":0,"lon":0.004},{"id":"A","lon":0,"lat":0}],"schema":"point_query/v1","radius_m":150}`
	want := `{"schema":"point_matches/v1","rows":[{"id":"A","nearest":"a","distance_mm":111195,"matches":[{"id":"a","distance_mm":111195},{"id":"b","distance_mm":111195},{"id":"z","distance_mm":111195}]},{"id":"z","nearest":"a","distance_mm":333585,"matches":[]}]}`
	var out bytes.Buffer
	err := run(nil, strings.NewReader(sample+"\r\n"+input), &out)
	if err != nil || out.String() != reply+"\n"+want+"\n" {
		t.Fatalf("unexpected stream: %v %s", err, out.String())
	}
}

func TestMatchOrder(t *testing.T) {
	// Distance comes before ID, including a coincident point and a rounded tie.
	line := strings.Replace(sample, `{"id":"b","lat":0,"lon":0.001}`,
		`{"id":"a","lat":0,"lon":0.001},{"id":"z","lat":0,"lon":0},{"id":"b","lat":0.001,"lon":0}`, 1)
	q, err := parse([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	got := neighbours(q.origins[0], q.targets, q.radiusMM)
	want := []match{{"z", 0}, {"a", 111195}, {"b", 111195}}
	if got.Nearest != "z" || !slices.Equal(got.Matches, want) {
		t.Fatalf("unexpected match order: %+v", got)
	}
}

func TestGeometry(t *testing.T) {
	for _, test := range []struct {
		name, origin, targets string
		radius                int
		nearest               string
		mm                    int64
		count                 int
	}{
		// The corner is inside a 1 km bounding square. The closer point lies outside it.
		{"wrong bounding box", `"lat":0,"lon":0`,
			`{"id":"corner","lat":0.0085,"lon":0.0085},{"id":"outside","lat":0,"lon":0.01}`,
			1000, "outside", 1111949, 0},
		{"high latitude", `"lat":89.99,"lon":0`,
			`{"id":"north","lat":89.99,"lon":1},{"id":"other","lat":89.989,"lon":0}`,
			20, "north", 19407, 1},
		{"antimeridian", `"lat":0,"lon":179.999`,
			`{"id":"across","lat":0,"lon":-179.999},{"id":"same_side","lat":0,"lon":179.996}`,
			223, "across", 222390, 1},
		{"antipodes", `"lat":0,"lon":0`, `{"id":"far","lat":0,"lon":180}`,
			10000, "far", 20015086796, 0},
		{"pole", `"lat":-90,"lon":-180`, `{"id":"same","lat":-90,"lon":90}`,
			1, "same", 0, 1},
		// Equatorial distances of 1000.4 mm and 1000.6 mm straddle the rounded cutoff.
		{"round before comparing", `"lat":0,"lon":0`,
			`{"id":"out","lat":0,"lon":8.998611988822818e-6},{"id":"in","lat":0,"lon":8.99681334561098e-6}`,
			1, "in", 1000, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			line := fmt.Sprintf(`{"schema":"point_query/v1","radius_m":%d,"origins":[{"id":"o",%s}],"targets":[%s]}`, test.radius, test.origin, test.targets)
			var out bytes.Buffer
			if err := run(nil, strings.NewReader(line), &out); err != nil {
				t.Fatal(err)
			}
			var got struct{ Rows []row }
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || len(got.Rows) != 1 {
				t.Fatalf("invalid response: %s", out.String())
			}
			r := got.Rows[0]
			if r.Nearest != test.nearest || r.DistanceMM != test.mm || len(r.Matches) != test.count ||
				(test.count == 1 && r.Matches[0] != (match{test.nearest, test.mm})) {
				t.Fatalf("unexpected row: %+v", r)
			}
		})
	}
}

func refuse(t *testing.T, input string) {
	t.Helper()
	var out bytes.Buffer
	if run(nil, strings.NewReader(input), &out) == nil || out.Len() != 0 {
		t.Fatalf("accepted or emitted output for invalid input (%d bytes)", len(input))
	}
}

func TestRefusals(t *testing.T) {
	for _, bad := range []string{"\n", "null", "[]", "{}", sample + " null", sample + sample,
		sample[:len(sample)-1], sample[:len(sample)-1] + `,"extra":false}`} {
		refuse(t, bad)
	}
	for from, replacements := range map[string][]string{
		`"schema":"point_query/v1"`:        {`"schema":"point_query/v2"`, `"schema":null`, `"Schema":"point_query/v1"`, `"schema":"point_query/v1","sch\u0065ma":"point_query/v1"`},
		`"radius_m":150,`:                  {"", `"radius_m":null,`, `"radius_m":true,`, `"radius_m":0,`, `"radius_m":10001,`, `"radius_m":1.0,`, `"radius_m":"1",`},
		`"id":"a"`:                         {`"id":"a","id":"a"`, `"iD":"a"`, `"id":null`, `"id":0`, `"id":""`, `"id":"a b"`, `"id":"é"`, `"id":"` + strings.Repeat("x", 65) + `"`},
		`"lat":0,`:                         {"", `"lat":null,`, `"lat":-91,`, `"lat":90.001,`, `"lat":true,`, `"lat":"0",`, `"lat":1e999,`, `"lat":0,"lat":1,`},
		`"lon":0.001`:                      {`"lon":-180.1`, `"lon":181`, `"lon":null`, `"lon":NaN`, `"lon":0,"extra":1`},
		`[{"id":"a","lat":0,"lon":0}]`:     {"null", "[]", "[null]", `[{"id":"a","lat":0,"lon":0},{"id":"a","lat":1,"lon":0}]`},
		`[{"id":"b","lat":0,"lon":0.001}]`: {"{}", "[]", `[{"id":"b","lat":0,"lon":0},{"id":"b","lat":0,"lon":0}]`},
	} {
		for _, replacement := range replacements {
			refuse(t, strings.Replace(sample, from, replacement, 1))
		}
	}
	var out bytes.Buffer
	if run([]string{"arg"}, strings.NewReader(sample), &out) == nil || out.Len() != 0 {
		t.Fatal("accepted arguments")
	}
	if run(nil, strings.NewReader(sample+"\n"+sample+"[]\n"+sample), &out) == nil || out.String() != reply+"\n" {
		t.Fatal("invalid line must stop the stream after the preceding valid response")
	}
}

func TestLimits(t *testing.T) {
	line := sample + strings.Repeat(" ", maxLine-len(sample))
	var out bytes.Buffer
	if err := run(nil, strings.NewReader(line+"\r\n"), &out); err != nil || out.String() != reply+"\n" {
		t.Fatalf("line at the limit: %v", err)
	}
	refuse(t, line+" \n")

	// Exercise both input limits without materializing a dense join.
	var buf bytes.Buffer
	for i := 0; i < 50001; i++ {
		if i != 0 {
			buf.WriteByte(',')
		}
		fmt.Fprintf(&buf, `{"id":"p%d","lat":0,"lon":0}`, i)
		n := i + 1
		if n != 3000 && n != 3001 && n != 50000 && n != 50001 {
			continue
		}
		layer := `{"id":"a","lat":0,"lon":0}`
		if n >= 50000 {
			layer = `{"id":"b","lat":0,"lon":0.001}`
		}
		_, err := parse([]byte(strings.Replace(sample, layer, buf.String(), 1)))
		if (err == nil) != (n == 3000 || n == 50000) {
			t.Fatalf("unexpected validation for %d points: %v", n, err)
		}
	}
}
