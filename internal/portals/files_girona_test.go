package portals

import (
	"fmt"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Synthetic examples of header-only padding observed in two Girona exports
// on 2026-12-23. The first file has a blank final header and the second a space.
// https://cdn.girona.cat/umat/Equipaments_esportius.csv
// https://terra.girona.cat/opendata/storage/f/2018-02-20T12:37:21.955Z/retribucions-eventuals-2006-2017.csv
func TestGironaCSVExtraHeader(t *testing.T) {
	q := Request{Portal: "girona", Limit: 1, Columns: []string{"name"}, Filters: map[string]string{"id": "02"}}
	for _, final := range []string{`""`, `" "`} {
		csv := "\xef\xbb\xbf" + `"id";" name";` + final + "\r\n" + `"01";"a;b"
"02";"line
two"`
		got, err := fileRows([]byte(csv), "CSV", q)
		if err != nil || !strings.Contains(got.Note, "trailing blank header") || *got.Total != 1 || len(got.Datasets[0].Fields) != 2 || len(got.Rows) != 1 || got.Rows[0]["name"] != "line\ntwo" || len(got.Rows[0]) != 1 {
			t.Fatal(got, err)
		}
	}
	regular, err := fileRows([]byte("id;name\n02;two\n"), "CSV", q)
	if err != nil || regular.Note != "" || *regular.Total != 1 {
		t.Fatal(regular, err)
	}
}

func TestGironaCSVExtraHeaderStrictness(t *testing.T) {
	for _, raw := range []string{
		"a;b;\n",             // No data to verify the width.
		"a;b;\n1;2;\n",       // Even a blank data cell cannot be discarded.
		"a;b;\n1;2\n3;4;5\n", // Check beyond the requested page.
		"a;b;\n1;2\n3\n",
		"a;b;\n1;2\n3;\"unclosed\n",
		"a; a ;\n1;2\n",
		"a;;b\n1;2\n",
		"a;b;;\n1;2;\n",
		"a;\n1\n",
		"a,b,\n1,2\n", // Only observed on semicolon exports.
		"a;b;c\n1;2\n",
	} {
		_, err := fileRows([]byte(raw), "CSV", Request{Portal: "girona", Limit: 1})
		if e, ok := err.(*snapshot.Error); !ok || e.Code != "schema_changed" {
			t.Fatalf("unexpected result for %q: %v", raw, err)
		}
	}
	extra := []byte("a;b;\n1;2\n3;4\n")
	if _, err := fileRows(extra, "CSV", Request{Portal: "aoc", Limit: 1}); err == nil {
		t.Fatal("applied Girona padding convention to another portal")
	}
	if _, err := LocalTable(extra, "CSV", nil); err == nil {
		t.Fatal("applied Girona padding convention to an unnamed local file")
	}
	q := Request{Portal: "girona", Limit: 1, Columns: []string{"a"}}
	for _, limits := range [][2]int{{1, 4}, {2, 3}} {
		_, err := decodeFile(extra, "CSV", q, limits[0], limits[1], false)
		if e, ok := err.(*snapshot.Error); !ok || e.Code != "budget_exceeded" {
			t.Fatal("row or cell budget bypassed", err)
		}
	}
	var wide strings.Builder
	for i := 0; i < 512; i++ {
		fmt.Fprintf(&wide, "c%d;", i)
	}
	wide.WriteString("\n" + strings.Repeat("x;", 511) + "x\n")
	if _, err := fileRows([]byte(wide.String()), "CSV", Request{Portal: "girona", Limit: 1}); err == nil {
		t.Fatal("padding bypassed header size limit")
	}
}

// Malformed quotations are ambiguous. Keep the strict CSV parser for both
// AOC and Girona, even when the remaining row width would otherwise match.
// AOC export structures observed on 2026-12-23.
// https://dadesobertes.seu-e.cat/dataset/c2448141-acaf-4193-9abe-554fced5eb6a/resource/6558b33d-bbed-4318-bd36-3d2fb7a311c9/download/carrecs_electes.csv
// https://dadesobertes.seu-e.cat/dataset/e983db94-eef1-493d-b443-d0e44b1289f0/resource/fe7443dd-5e5e-498f-b57b-60b61c3c9d1d/download/tramitsperclassificacio.csv
func TestCSVRejectAmbiguousQuoting(t *testing.T) {
	for _, raw := range []string{
		`"a","b"
"1",""alpha ""beta"" value""`,
		`a,b
1,"alpha "beta" value"`,
		`"a";"b";""
"1";"alpha "beta" value"`,
	} {
		for _, portal := range []string{"aoc", "girona"} {
			if _, err := fileRows([]byte(raw), "CSV", Request{Portal: portal, Limit: 1}); err == nil {
				t.Fatalf("%s accepted ambiguous quoting", portal)
			}
		}
	}
}
