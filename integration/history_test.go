package integration_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Use a frozen cohort with the publisher receipts and boundary tables.
// Verify page accounting for every dataset, then exercise the public API
// on a multi-edition Barcelona dataset and a pair of regional time series.
func TestPortalHistoryReal(t *testing.T) {
	dir := os.Getenv("CIVIC_HISTORY")
	if dir == "" {
		t.Skip("set CIVIC_HISTORY to the historical coverage directory")
	}
	var report struct {
		Datasets   []object `json:"datasets"`
		Boundaries []string `json:"territory_table_ids"`
		District   string   `json:"district_table_id"`
		Timezone   string   `json:"timezone"`
	}
	readPortalFixture(t, filepath.Join(dir, "report.json"), &report)
	cohort, err := os.ReadFile(filepath.Join(dir, "cohort.txt"))
	check(t, err)
	missing := map[string]bool{}
	for _, id := range strings.Fields(string(cohort)) {
		missing[id] = true
	}
	ids := map[string]any{}
	var target object
	for _, ds := range report.Datasets {
		base := ds["base_sample_id"].(string)
		if !missing[base] {
			t.Fatalf("duplicate or unknown sample %s", base)
		}
		delete(missing, base)
		scope := ds["coverage"].(object)["scope"].(object)
		key := scope["dataset_id"].(string)
		ids[key] = ds["history_id"]
		pages := ds["pages"].([]any)
		var rows, distinct float64
		for _, raw := range pages {
			page := raw.(object)
			rows += page["rows"].(float64)
			distinct += page["added"].(float64)
		}
		if len(pages) < 2 || scope["rows"] != distinct || ds["sampled_rows"] != rows || ds["duplicates"] != rows-distinct || scope["sample_id"] != ds["history_id"] {
			t.Fatalf("inconsistent page counts for %s", key)
		}
		// The prefix contains multiple calendar days from a single year.
		if strings.HasPrefix(key, "181c302f") && ds["baseline"].(object)["buckets"] != 1.0 {
			t.Fatal("baseline and historical period units differ")
		}
		if strings.HasPrefix(key, "9bb28151") {
			target = ds
		}
	}
	if len(missing) > 0 || target == nil || ids["txkt-yjtq"] == nil || ids["v8i4-fa4q"] == nil {
		t.Fatal("incomplete historical cohort")
	}
	compareStdio(t, binaries(t), filepath.Join(dir, "store"), func(call func(string, object) object) {
		got := call("get_portal_history", object{"history_id": target["history_id"], "territory_table_ids": report.Boundaries, "district_table_id": report.District, "timezone": report.Timezone})
		if !reflect.DeepEqual(got, target) || got["result_sha256"] == nil {
			t.Fatal("history differs from offline replay")
		}
		plan := call("plan_portal_join", object{"left_sample_id": ids["txkt-yjtq"], "right_sample_id": ids["v8i4-fa4q"], "territory_table_ids": report.Boundaries})["plan"].(object)
		if plan["verified"] != true {
			t.Fatal("unverified housing recommendation")
		}
		best := plan["best"].(object)
		result := call("join_portals", best["join"].(object))
		if result["total_pairs"] != best["total_pairs"] || result["matched_buckets"] != best["matched_buckets"] {
			t.Fatal("history join differs from recommendation")
		}
	})
}
