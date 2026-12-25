package integration_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Exercise a real offline replay, including the guarded precision outcome.
// The test never requests new pages or opens a remote session.
func TestExpansionStdio(t *testing.T) {
	dir := os.Getenv("CIVIC_EXPANSION_QA")
	matrix := os.Getenv("CIVIC_MATRIX_QA")
	if dir == "" || matrix == "" {
		t.Skip("set CIVIC_EXPANSION_QA and CIVIC_MATRIX_QA for the saved expansion and source matrix")
	}
	bin, root := binaries(t), filepath.Join(dir, "store")
	var expected object
	readPortalFixture(t, filepath.Join(dir, "final.json"), &expected)
	id := expected["expansion_id"]
	replay := cli(t, bin, root, object{"expansion_id": id}, "replay_catalog_expansion", "-matrix-store", filepath.Join(matrix, "store"))
	if !reflect.DeepEqual(expected, replay) {
		t.Fatal("offline expansion changed")
	}
	compareStdio(t, bin, root, func(call func(string, object) object) {
		for _, mode := range []string{"space_time", "municipality_time"} {
			stats := expected["modes"].(object)[mode].(object)
			for _, complete := range []bool{false, true} {
				query := object{"expansion_id": id, "limit": 1, "mode": mode, "complete_only": complete}
				page := call("read_catalog_expansion", query)
				field := "checks"
				if complete {
					field = "complete_matches"
				}
				if page["total"] != stats[field] || !reflect.DeepEqual(page["summary"], expected) {
					t.Fatal("inconsistent page summary", mode)
				}
				if page["total"] == 0.0 {
					continue
				}
				if len(page["sources"].([]any)) != 2 {
					t.Fatal("expected source details for both sides")
				}
				hit := page["checks"].([]any)[0].(object)
				q := call("assess_join_quality", hit["assessment"].(object))
				if q["result_sha256"] != hit["quality_sha256"] || q["decision"] != hit["decision"] || q["compatibility"].(object)["total_pairs"] != hit["total_pairs"] {
					t.Fatal("quality replay changed", mode)
				}
				if complete && (hit["partial"] != false || q["left"].(object)["complete_query"] != true || q["right"].(object)["complete_query"] != true) {
					t.Fatal("partial result in complete filter")
				}
				if page["next_offset"] != nil {
					query["offset"] = page["next_offset"]
					if call("read_catalog_expansion", query)["result_sha256"] == page["result_sha256"] {
						t.Fatal("cursor did not advance")
					}
				}
			}
		}
		blocked := call("read_catalog_expansion", object{"expansion_id": id, "decision": "blocked", "limit": 1})
		if blocked["total"] != 0.0 {
			hit := blocked["checks"].([]any)[0].(object)
			q := call("assess_join_quality", hit["assessment"].(object))
			if hit["decision"] != "blocked" || hit["quality_sha256"] != q["result_sha256"] || hit["status"] == "insufficient_precision" && hit["total_pairs"] != nil {
				t.Fatal("blocked check must not invent a count")
			}
		}
	})
}
