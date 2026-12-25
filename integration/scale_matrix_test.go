package integration_test

import (
	"os"
	"path/filepath"
	"testing"
)

// Recheck a matrix in a separate read-only store, then run an ordinary
// compatibility check on its original pinned input pages.
func TestScaleMatrixStdio(t *testing.T) {
	dir := os.Getenv("CIVIC_MATRIX_QA")
	root := os.Getenv("CIVIC_MATRIX_ROOT")
	if dir == "" || root == "" {
		t.Skip("set CIVIC_MATRIX_QA and CIVIC_MATRIX_ROOT for both pinned catalog audits")
	}
	bin := binaries(t)
	for _, c := range []struct{ name, source string }{
		{"original", "portal-catalog"}, {"combined", "gtfs-rt/catalog"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var receipt, q, hit object
			readPortalFixture(t, filepath.Join(dir, c.name+".json"), &receipt)
			readPortalFixture(t, filepath.Join(dir, "requests", c.name+".json"), &q)
			compareStdio(t, bin, filepath.Join(dir, "store"), func(call func(string, object) object) {
				page := call("read_catalog_matrix", q)
				summary := page["summary"].(object)
				mode := receipt["modes"].(object)["space_time"].(object)
				if summary["matrix_id"] != receipt["matrix_id"] || summary["matched_pairs"] != receipt["matched_pairs"] || page["total"] != mode["matched"] || len(page["checks"].([]any)) != 1 {
					t.Fatal("matrix receipt mismatch")
				}
				hit = page["checks"].([]any)[0].(object)
				q["complete_only"] = true
				if call("read_catalog_matrix", q)["total"] != mode["matched"].(float64)-mode["partial_matches"].(float64) {
					t.Fatal("partial page filter")
				}
			})
			compareStdio(t, bin, filepath.Join(root, c.source, "store"), func(call func(string, object) object) {
				join := hit["join"].(object)
				join["mode"] = "exact"
				measured := call("check_compatibility", join)
				for _, field := range []string{"status", "total_pairs", "cardinality", "partial"} {
					if measured[field] != hit[field] {
						t.Fatalf("incorrect %s for replayed pair", field)
					}
				}
			})
		})
	}
}

// The independent counts are computed from both original CSV archives,
// before matching the derived Parquet projection against distinct hours.
func TestScaleTrafficClockStdio(t *testing.T) {
	dir := os.Getenv("CIVIC_MATRIX_QA")
	if dir == "" {
		t.Skip("set CIVIC_MATRIX_QA to the prepared traffic clock audit")
	}
	bin := binaries(t)
	compareStdio(t, bin, filepath.Join(dir, "store"), func(call func(string, object) object) {
		for _, m := range []string{"05", "10"} {
			var q, ref, agg, csv object
			readPortalFixture(t, filepath.Join(dir, "requests", m+"-hour.json"), &q)
			readPortalFixture(t, filepath.Join(dir, m+"-independent.json"), &ref)
			readPortalFixture(t, filepath.Join(dir, "requests", m+"-aggregate.json"), &agg)
			readPortalFixture(t, filepath.Join(dir, m+"-source-aggregate.json"), &csv)
			if call("aggregate_table", agg)["groups_sha256"] != csv["groups_sha256"] {
				t.Fatal("aggregate mismatch", m)
			}
			result := call("join_portals", q)
			invalid, _ := result["left"].(object)["excluded"].(object)["invalid_time"].(float64)
			if result["total_pairs"] != ref["pairs"] || result["matched_buckets"] != ref["hours"] || invalid != ref["dropped"] {
				t.Fatal("independent clock mismatch", m)
			}
			q["mode"] = "exact"
			test := call("check_compatibility", q)
			if test["total_pairs"] != ref["pairs"] || test["status"] != "matched" {
				t.Fatal("compatibility mismatch", m)
			}
		}
	})
}
