package integration_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestIdescatCubesReal(t *testing.T) {
	dir := os.Getenv("CIVIC_IDESCAT_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_IDESCAT_AUDIT to the verified Idescat directory")
	}
	var entries []struct {
		Table string `json:"dataset_id"`
		ID    string `json:"capture_id"`
	}
	readPortalFixture(t, filepath.Join(dir, "journal.json"), &entries)
	ids := map[string]string{}
	for _, entry := range entries {
		if ids[entry.Table] != "" {
			t.Fatal("repeated table")
		}
		ids[entry.Table] = entry.ID
	}
	var reference struct {
		Captured int `json:"captured"`
		Pairs    struct {
			All struct {
				Total                  int
				Joint, Annual, Spatial struct{ TablePairs, CellPairs int }
			} `json:"all"`
		} `json:"pairs"`
	}
	readPortalFixture(t, filepath.Join(dir, "independent.json"), &reference)
	var audit struct {
		Tables []object `json:"tables"`
		Pairs  []struct {
			Left, Right                     string
			Temporal, Territorial, Combined int
		} `json:"pairs"`
	}
	readPortalFixture(t, filepath.Join(dir, "report.json"), &audit)
	n := len(entries)
	expected := reference.Pairs.All
	if n < 2 || n != reference.Captured || len(audit.Tables) != n || len(audit.Pairs) != n*(n-1)/2 || len(audit.Pairs) != expected.Total {
		t.Fatal("incomplete audit")
	}
	var stats [3]struct{ TablePairs, CellPairs int }
	seen := map[[2]string]bool{}
	for _, p := range audit.Pairs {
		if p.Left == p.Right || ids[p.Left] == "" || ids[p.Right] == "" || seen[[2]string{p.Left, p.Right}] || seen[[2]string{p.Right, p.Left}] {
			t.Fatal("invalid matrix entry")
		}
		seen[[2]string{p.Left, p.Right}] = true
		for i, v := range []int{p.Temporal, p.Territorial, p.Combined} {
			if v > 0 {
				stats[i].TablePairs++
				stats[i].CellPairs += v
			}
		}
	}
	if stats[0] != expected.Annual || stats[1] != expected.Spatial || stats[2] != expected.Joint {
		t.Fatal("matrix and independent counts differ", stats)
	}
	bin := binaries(t)
	compareStdio(t, bin, filepath.Join(dir, "store"), func(call func(string, object) object) {
		search := call("search_idescat", object{"limit": 2})
		if search["total"] != float64(n) || search["next_offset"] != 2.0 {
			t.Fatal("offline search differs from cohort")
		}
		id := ids["afi/8604/8704"]
		page := call("read_idescat", object{"capture_id": id, "offset": 20, "limit": 2})
		if page["next_offset"] != 22.0 {
			t.Fatal("second page unavailable")
		}
		profile := call("profile_portal", object{"capture_ids": []string{id}, "full_cube": true})
		if profile["scope"].(object)["rows"] != page["total"] {
			t.Fatal("cube/profile disagree")
		}
		for _, p := range [][2]string{{"afi/8604/8704", "xp/9122/10002"}, {"eut/935/4737", "eut/950/4742"}, {"afi/8604/8704", "pibt/21129/24938"}, {"pibt/21129/24938", "ee/20907/24699"}} {
			plan := call("plan_idescat_join", object{"left_capture_id": ids[p[0]], "right_capture_id": ids[p[1]]})
			if p[1] == "pibt/21129/24938" && plan["combined"] != nil {
				t.Fatal("mixed geographic levels")
			}
			for _, k := range []string{"temporal", "territorial", "combined"} {
				if item, ok := plan[k].(object); ok {
					got := call("join_portals", item["join"].(object))
					if got["total_pairs"] != item["pairs"] || got["result_sha256"] != item["result_sha256"] {
						t.Fatalf("plan mismatch %s %v", k, p)
					}
				} else if k == "temporal" || p[1] != "pibt/21129/24938" {
					t.Fatal("missing comparison", p, k)
				}
			}
		}
		var q, answer object
		readPortalFixture(t, filepath.Join(dir, "semester.json"), &q)
		readPortalFixture(t, filepath.Join(dir, "semester-result.json"), &answer)
		if !reflect.DeepEqual(call("join_portals", q), answer) {
			t.Fatal("semester join differs from reference")
		}
	})
	compareStdio(t, bin, filepath.Join(dir, "regional", "store"), func(call func(string, object) object) {
		var q, answer object
		readPortalFixture(t, filepath.Join(dir, "regional", "join.json"), &q)
		readPortalFixture(t, filepath.Join(dir, "regional", "answer.json"), &answer)
		var ids object
		readPortalFixture(t, filepath.Join(dir, "regional", "plan.json"), &ids)
		plan := call("plan_idescat_join", ids)
		if plan["combined"].(object)["pairs"] != answer["total_pairs"] {
			t.Fatal("regional plan disagrees with direct join")
		}
		if !reflect.DeepEqual(call("join_portals", q), answer) {
			t.Fatal("regional join differs from reference")
		}
	})
}
