package integration_test

import (
	"os"
	"testing"
)

func TestResearchOffline(t *testing.T) {
	root, id := os.Getenv("CIVIC_RESEARCH_STORE"), os.Getenv("CIVIC_RESEARCH_ID")
	if root == "" || id == "" {
		t.Skip("set CIVIC_RESEARCH_STORE and CIVIC_RESEARCH_ID for the two-year export")
	}
	compareStdio(t, binaries(t), root, func(call func(string, object) object) {
		d := call("get_research_coverage", object{"dataset_sha256": id})
		if d["cells"] != 1875.0 || d["hours"] != 17544.0 || d["cell_hours"] != 32895000.0 {
			t.Fatal(d["cells"], d["hours"])
		}
		months := d["months"].([]any)
		a := months[15].(object)
		if a["noise"].(object)["rows"] != 7434634.0 || a["bicing"].(object)["fresh_id_hours"] != 367430.0 || a["noise"].(object)["usable_id_hours"] != 123670.0 || months[22].(object)["bicing"].(object)["unknown_denominator_reason"] != "missing_bicing_pair" {
			t.Fatal("reference data or masks changed")
		}
		for _, table := range []string{"panel", "sensors", "links"} {
			r := call("read_research_panel", object{"dataset_sha256": id, "table": table, "month": "2025-04", "offset": 4, "limit": 3})
			if len(r["rows"].([]any)) != 3 || r["next_offset"] != 7.0 {
				t.Fatal(r)
			}
		}
		r := call("read_research_panel", object{"dataset_sha256": id, "table": "panel", "month": "2025-11", "limit": 1})
		row := r["rows"].([]any)[0].([]any)
		if row[18] != "" || row[19] != "missing_bicing_pair" || row[20] != "" {
			t.Fatal(row)
		}
	})
}
