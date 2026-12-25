package indicators

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestCubeSemanticLabels(t *testing.T) {
	total := 2
	column := func(label string) map[string]any {
		return map[string]any{"CONCEPT": "X", "CONCEPT_unit": map[string]any{"decimals": 1}, "CONCEPT_label": label, "value": nil}
	}
	result := portals.Result{Portal: "idescat", Mode: "jsonstat_cells", Total: &total, Rows: []map[string]any{column("Taxa (%)"), column("Taxa (%)")}, Datasets: []portals.Dataset{{Title: "Rates", Fields: []portals.Field{{Name: "CONCEPT", Type: "category", Label: "Concepte"}, {Name: "CONCEPT_unit", Type: "object"}, {Name: "YEAR", Type: "category", Label: "Any"}}}}}
	source := SemanticSource{}
	for _, n := range []string{"CONCEPT", "YEAR", "value", "CONCEPT_unit", "status", "CONCEPT_label"} {
		source.Measures = append(source.Measures, fieldSemantic(n, ""))
	}
	describeCube(&source, result)
	m := source.Measures
	if len(m) != 6 || m[0].Label != "Concepte" || m[0].Role != "dimension" || m[1].Role != "time" || m[2].Unit != "%" || m[2].Label != "Rates" || m[3].Unit != "" || m[4].Role != "category" || m[5].Role != "record" || len(source.Contracts) > 0 {
		t.Fatal(m)
	}
	for _, test := range []struct{ a, b, want string }{
		{"durada (minuts)", "durada (minuts)", "min"},
		{"població de 15 anys o més (milers)", "població total (milers)", "thousand persons"},
		{"valor (milions €)", "valor (milions €)", "million EUR"},
		{"valor (milers)", "valor (milers)", ""},
		{"Taxa (%)", "durada (minuts)", ""},
		{"Taxa (%)", "nombre", ""},
		{"nombre", "nombre", ""},
	} {
		result.Rows = []map[string]any{column(test.a), column(test.b)}
		describeCube(&source, result)
		if m[2].Unit != test.want {
			t.Fatal(test, m[2])
		}
	}
	result.Rows = []map[string]any{column("Taxa (%)"), column("Taxa (%)")}
	for _, change := range []func(*portals.Result){
		func(v *portals.Result) { v.More = true }, func(v *portals.Result) { v.Request.Columns = []string{"value"} }, func(v *portals.Result) { v.Total = nil },
		func(v *portals.Result) { v.Request.Offset = 1 }, func(v *portals.Result) { v.Rows = []map[string]any{column("Taxa (%)")} },
		func(v *portals.Result) {
			v.Rows = []map[string]any{column("Taxa (%)"), column("Taxa (%)")}
			v.Rows[1]["CONCEPT_unit"] = map[string]any{"symbol": "kg"}
		},
	} {
		v := result
		change(&v)
		describeCube(&source, v)
		if m[2].Unit != "" {
			t.Fatal(m)
		}
	}
}
func TestCubeSemanticSavedCaptures(t *testing.T) {
	dir := os.Getenv("CIVIC_IDESCAT_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_IDESCAT_AUDIT to a local Idescat audit")
	}
	all, err := captureSources(t.Context(), filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	measured := 0
	units := map[string]int{}
	for _, s := range all {
		if s.Portal != "idescat" {
			continue
		}
		for _, m := range s.Measures {
			if m.Field == "value" {
				if m.ID != "statistical_cell" || m.Basis != "adapter" || m.Role != "measurement" || len(s.Contracts) != 0 {
					t.Fatal(m)
				}
				measured++
				units[m.Unit]++
			}
		}
	}
	if measured == 0 {
		t.Fatal("missing statistical cells")
	}
	t.Logf("Idescat captures=%d value_fields=%d units=%v", len(all), measured, units)
}
