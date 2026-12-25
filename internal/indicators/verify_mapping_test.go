package indicators

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

func verifyPair(t *testing.T, root string, items ...mapping) (MappingCheck, error) {
	t.Helper()
	save(t, root, items...)
	ss, err := library(nil).packSources(t.Context(), root, "mapping")
	if err != nil {
		return MappingCheck{}, err
	}
	if len(ss) != 2 {
		t.Fatal(ss)
	}
	return verifyMappings(t.Context(), root, ss[0], ss[1], nil)
}

func TestMappedPairsCSVAndParquet(t *testing.T) {
	root := t.TempDir()
	a := setupTable(t, root, "left", "area,year,duration,t\n01,2019,1,100\n01,2020,2,0\n01,2021,0,-40\n", "min")
	type row struct {
		T    string `parquet:"temp"`
		Time int64  `parquet:"seconds"`
		Area string `parquet:"region"`
		Year int64  `parquet:"y"`
	}
	var b bytes.Buffer
	if err := parquet.Write(&b, []row{{"-40", 0, "01", 2021}, {"212", 60, "01", 2019}, {"32", 120, "01", 2020}}); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	p := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	pin, _ := json.Marshal(tables.TablePin{DatasetID: "b", Format: "parquet", SHA256: snapshot.Hash(data), URL: "https://another.example.org/b", AccessDate: "2022-01-02"})
	info, err := tables.ImportTable(root, p, bytes.NewReader(pin))
	if err != nil {
		t.Fatal(err)
	}
	c := a
	c.SourceKey, c.TableID, c.Publisher = "right", info.ID, "Publisher B"
	c.TerritoryField, c.PeriodField, c.ValueField, c.Unit = "region", "y", "seconds", "s"
	at, ct := a, c
	at.Indicator, at.Label, at.Unit, at.ValueField = "temp", "Temperature", "degC", "t"
	ct.Indicator, ct.Label, ct.Unit, ct.ValueField = "temp", "Temperature", "degF", "temp"
	v, err := verifyPair(t, root, a, at, ct, c)
	if err != nil || v.Status != "equivalent_projection" || v.Equal != 6 || v.Indicators != 2 || v.LeftCells != 6 || v.RightCells != 6 || v.LeftGaps != 0 || v.RightGaps != 0 {
		t.Fatal(v, err)
	}
	v, err = verifyPair(t, root, a, at, c)
	if err != nil || v.Status != "contract_differs" || !slices.Contains(v.Reasons, "indicator_set_differs") {
		t.Fatal(v, err)
	}
	path := filepath.Join(root, tables.TableDir, info.ID, "source")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyPair(t, root, a, c); err == nil {
		t.Fatal("accepted altered bytes")
	}
}

func TestMappingVerdicts(t *testing.T) {
	root := t.TempDir()
	const header = "area,year,duration\n"
	const body = "01,2019,1\n01,2020,0\n01,2021,2\n"
	for _, test := range []struct {
		name, left, right, status, reason string
		change                            func(*mapping, *mapping)
	}{
		{"order", body, "01,2021,2.0\n01,2020,0\n01,2019,1\n", "equivalent_projection", "same_contract_keys_and_normalized_values", nil},
		{"large_decimal", "01,2019,9007199254740992\n", "01,2019,9007199254740993\n", "values_differ", "observations_differ", nil},
		{"raw_codes", body, strings.ReplaceAll(body, "01,", "1,"), "coverage_differs", "keys_differ", nil},
		{"missing_zero", body, "01,2019,1\n01,2020,NA\n01,2021,2\n", "coverage_differs", "missingness_differs", func(a, b *mapping) { b.Missing = []string{"NA"} }},
		{"same_hole", "01,2019,1\n", "01,2019,1.0\n", "partial_coverage", "incomplete_calendar", nil},
		{"same_nulls", "01,2019,\n", "01,2019,NA\n", "partial_coverage", "incomplete_calendar", func(a, b *mapping) { b.Missing = []string{"NA"} }},
		{"shared", body, body, "shared_input", "shared_input_bytes", nil},
		{"publisher", body, strings.Replace(body, "1\n", "1.0\n", 1), "same_publisher", "same_publisher_label", func(a, b *mapping) {
			a.Publisher = "Ferrocarrils de la Generalitat de Catalunya (FGC)"
			b.Publisher = "Ferrocarrils de la Generalitat de Catalunya"
		}},
		{"unknown_label", body, strings.Replace(body, "1\n", "1.0\n", 1), "publisher_unknown", "missing_publisher_label", func(a, b *mapping) { b.Publisher = "---" }},
		{"window", body, body, "contract_differs", "window_differs", func(a, b *mapping) { b.End = "2023" }},
		{"method", body, body, "contract_differs", "method_differs", func(a, b *mapping) { b.Method = "new method" }},
		{"unit", body, body, "contract_differs", "unit_differs", func(a, b *mapping) { b.Unit = "person" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := setupTable(t, root, "left", header+test.left, "s")
			b := setupTable(t, root, "right", header+test.right, "s")
			if test.change != nil {
				test.change(&a, &b)
			}
			v, err := verifyPair(t, root, a, b)
			if err != nil || v.Status != test.status || !slices.Contains(v.Reasons, test.reason) {
				t.Fatal(v, err)
			}
			if test.name == "missing_zero" && (v.MissingDiff != 1 || v.RightGaps != 1 || v.Equal != 2) {
				t.Fatal(v)
			}
		})
	}
}
func TestMappingFailures(t *testing.T) {
	root := t.TempDir()
	const header = "area,year,duration\n"
	a := setupTable(t, root, "left", header+"01,2019,1\n", "s")
	for _, body := range []string{"01,2019,\n01,2019,1\n", "01,2020,1e2\n", "01,2019,3/4\n", "01,2022,1\n", ",2019,1\n", strings.Repeat("x", 161) + ",2019,1\n"} {
		b := setupTable(t, root, "right", header+body, "s")
		if _, err := verifyPair(t, root, a, b); err == nil {
			t.Fatal("invalid key or decimal accepted")
		}
	}
	b := setupTable(t, root, "right", header+"01,2020,2\n", "s")
	b.ValueField = "different"
	if _, err := verifyPair(t, root, a, b); err == nil {
		t.Fatal("missing field")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := verifyMappings(ctx, root, SemanticSource{}, SemanticSource{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := verifyMappings(t.Context(), root, SemanticSource{}, SemanticSource{}, nil); err == nil {
		t.Fatal("missing definitions")
	}
	for _, tt := range []struct{ unit, value, want string }{
		{"K", "273.15", "0"}, {"degF", "33", "5/9"}, {"degF", "-40", "-40"}, {"km", "0.001", "1000"}, {"%", "25", "1/4"}, {"min", "0.1", "6"}, {"mg/m3", "0.1", "100"}, {"Wh", "001", "1"}, {"s", tables.Null, ""},
	} {
		got, err := mappedNumber(&mapping{Unit: tt.unit}, tt.value)
		if got != tt.want || err != nil {
			t.Fatal(tt, got, err)
		}
	}
}
