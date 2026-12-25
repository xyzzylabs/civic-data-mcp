package indicators

import (
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// JSON-stat metrics vary by category. The flattened value column is a
// container for cells, not a series with a shared measurement contract.
func describeCube(s *SemanticSource, v portals.Result) {
	if v.Mode != "jsonstat_cells" || v.Portal != "idescat" || len(v.Datasets) != 1 {
		return
	}
	d := v.Datasets[0]
	dimensions := map[string]string{}
	var metrics []string
	for _, f := range d.Fields {
		if f.Type == "category" {
			dimensions[f.Name] = f.Label
		}
		if k, ok := strings.CutSuffix(f.Name, "_unit"); ok {
			metrics = append(metrics, k)
		}
	}
	for i := range s.Measures {
		m := &s.Measures[i]
		if label, ok := dimensions[m.Field]; ok {
			role := "dimension"
			if m.Role == "time" {
				role = "time"
			}
			*m = Measure{ID: "jsonstat_" + strings.ToLower(m.Field), Label: label, Field: m.Field, Role: role, Basis: "adapter"}
			continue
		}
		switch {
		case m.Field == "value":
			*m = Measure{ID: "statistical_cell", Label: d.Title, Field: m.Field, Role: "measurement", Basis: "adapter", Method: "JSON-stat cell", Quality: "Check dimension categories, units and status per cell. A shared column does not imply a common measure."}
			if len(metrics) == 1 {
				m.Unit = cubeUnit(v, metrics[0])
			}
		case m.Field == "status" || strings.HasSuffix(m.Field, "_status"):
			*m = Measure{ID: "cell_status", Label: "Published status", Field: m.Field, Role: "category", Basis: "adapter"}
		case strings.HasSuffix(m.Field, "_unit"):
			*m = Measure{ID: "unit_metadata", Label: "Category unit or precision metadata", Field: m.Field, Role: "dimension", Basis: "adapter"}
		case strings.HasSuffix(m.Field, "_label"):
			*m = Measure{ID: "category_label", Label: "Published category label", Field: m.Field, Role: "record", Basis: "adapter"}
		}
	}
}

// The selection must fit on this page. Decimal precision alone is never
// a unit. Check each published category label including cells with null values.
func cubeUnit(v portals.Result, metric string) string {
	if v.Total == nil || *v.Total != len(v.Rows) || v.More || v.Request.Offset != 0 || len(v.Request.Columns) > 0 || (metric != "INDICATOR" && metric != "CONCEPT") {
		return ""
	}
	common := ""
	for _, row := range v.Rows {
		unit, ok := row[metric+"_unit"].(map[string]any)
		label, _ := row[metric+"_label"].(string)
		if !ok || unit == nil || label == "" || row[metric] == nil {
			return ""
		}
		for key := range unit {
			if key != "decimals" {
				return ""
			}
		}
		current := ""
		switch {
		case strings.HasSuffix(label, "(%)"):
			current = "%"
		case strings.HasSuffix(label, "(minuts)"):
			current = "min"
		case strings.HasSuffix(label, "(milions €)"):
			current = "million EUR"
		case strings.HasPrefix(label, "població ") && strings.HasSuffix(label, "(milers)"):
			current = "thousand persons"
		default:
			return ""
		}
		if common != "" && current != common {
			return ""
		}
		common = current
	}
	return common
}
