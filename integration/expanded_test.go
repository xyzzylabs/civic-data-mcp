package integration_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Use the frozen report as an independent process boundary. The CLI and
// MCP must reproduce its direct counts and the indexed join on raw samples.
func TestExpandedPortalReal(t *testing.T) {
	dir := os.Getenv("CIVIC_EXPANDED")
	if dir == "" {
		t.Skip("set CIVIC_EXPANDED to the saved expansion directory")
	}
	var report struct {
		Coverage   []object `json:"coverage"`
		Pairs      []object `json:"pairs"`
		Boundaries []string `json:"territory_table_ids"`
		Timezone   string   `json:"timezone"`
		Radius     float64  `json:"pair_radius_m"`
		Grain      string   `json:"grain"`
	}
	readPortalFixture(t, filepath.Join(dir, "report.json"), &report)
	n := len(report.Coverage)
	if n < 2 || len(report.Pairs) != n*(n-1)/2 {
		t.Fatal("incomplete sample matrix")
	}
	// Check single-source mode without forcing an implicit partner.
	compareStdio(t, binaries(t), filepath.Join(dir, "store"), func(call func(string, object) object) {
		expected := report.Coverage[0]
		got := call("plan_portal_join", object{"left_sample_id": expected["scope"].(object)["sample_id"], "territory_table_ids": report.Boundaries, "timezone": report.Timezone})
		if !reflect.DeepEqual(got["left"], expected) || got["plan"] != nil {
			t.Fatal("unexpected single-sample coverage")
		}
	})
	cases := map[string]object{}
	for _, p := range report.Pairs {
		best, ok := p["best"].(object)
		if !ok {
			continue
		}
		if p["verified"] != true {
			t.Fatal("unverified suggestion")
		}
		kind := "radius"
		if best["join"].(object)["spatial_predicate"] != nil {
			kind = "polygon"
		}
		if cases[kind] == nil {
			cases[kind] = p
		}
	}
	if len(cases) == 0 {
		t.Fatal("expected a verified match")
	}
	for kind, p := range cases {
		t.Run(kind, func(t *testing.T) {
			compareStdio(t, binaries(t), filepath.Join(dir, "store"), func(call func(string, object) object) {
				q := object{"left_sample_id": p["left_sample_id"], "right_sample_id": p["right_sample_id"], "timezone": report.Timezone, "territory_table_ids": report.Boundaries}
				if kind == "radius" {
					q["pair_radius_m"] = report.Radius
				}
				if report.Grain != "" {
					q["grain"] = report.Grain
				}
				result := call("plan_portal_join", q)
				if !reflect.DeepEqual(result["plan"], p) || result["result_sha256"] == nil {
					t.Fatal("plan differs from offline matrix")
				}
				best := p["best"].(object)
				match := call("join_portals", best["join"].(object))
				if match["total_pairs"] != best["total_pairs"] || match["matched_buckets"] != best["matched_buckets"] {
					t.Fatal("join differs from recommendation")
				}
				profile := call("profile_portal", object{"sample_id": p["left_sample_id"]})
				if !reflect.DeepEqual(profile["scope"], result["left"].(object)["scope"]) {
					t.Fatal("different sample scope")
				}
			})
		})
	}
}
