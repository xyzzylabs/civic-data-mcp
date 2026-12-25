package integration_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiscoveryStdio(t *testing.T) {
	bin, store := binaries(t), t.TempDir()
	compareStdio(t, bin, store, func(call func(string, object) object) {
		b := call("discover_sources", object{"month": "2025-04", "query": "Bicing"})
		if b["total"] != 2.0 {
			t.Fatal(b)
		}
		p := call("plan_query", object{"datasets": []string{"noise"}, "month": "2025-04"})
		if p["status"] != "blocked" || p["arguments"] != nil {
			t.Fatal(p)
		}
	})
}

// The online tools are absent by default. This session inspects the enabled
// tools and rejects unreviewed sources without contacting a publisher.
func TestAcquisitionStdio(t *testing.T) {
	bin := binaries(t)
	store := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "civic-data-mcp"), "-online", "-store", store)
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "acquisition-test", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	check(t, err)
	defer s.Close()
	l, err := s.ListTools(ctx, nil)
	check(t, err)
	hints := map[string]bool{}
	for _, tool := range l.Tools {
		hints[tool.Name] = tool.Annotations != nil && tool.Annotations.ReadOnlyHint
	}
	if read, ok := hints["prepare_dataset"]; !ok || read || !hints["search_portal"] || !hints["query_portal"] || !hints["replay_portal"] || hints["capture_portal"] || !hints["profile_portal"] || !hints["join_portals"] || !hints["search_portal_catalog"] || !hints["plan_portal_join"] || !hints["get_portal_history"] || !hints["plan_idescat_join"] || !hints["search_idescat"] || !hints["read_idescat"] || !hints["list_gtfs_rt"] || !hints["read_gtfs_rt"] || hints["prepare_gtfs"] || hints["capture_gtfs"] || !hints["get_gtfs_history"] || !hints["match_gtfs_rt"] || len(hints) != 77 || !hints["source_history"] || !hints["semantic_catalog"] || !hints["audit_equivalence"] || !hints["transit_isochrone"] || !hints["match_indicators"] || !hints["discover_apis"] || !hints["find_factors"] || !hints["answer_query"] || !hints["search"] || !hints["pivot_table"] || !hints["read_catalog_expansion"] || !hints["assess_join_quality"] || !hints["read_catalog_matrix"] || !hints["aggregate_table"] || !hints["check_compatibility"] || !hints["doctor"] || !hints["read_traffic"] || !hints["read_mobility_flows"] || !hints["read_mobility_gauges"] || !hints["get_research_quality"] || !hints["get_research_coverage"] || !hints["read_research_panel"] || !hints["join_gtfs_context"] || !hints["gtfs_route_reliability"] {
		t.Fatal(hints)
	}
	call := func(name string, q object, shouldFail bool) object {
		r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: q})
		check(t, err)
		if r.IsError != shouldFail {
			t.Fatalf("unexpected result for %s: %v", name, r.Content)
		}
		if shouldFail {
			return nil
		}
		return r.StructuredContent.(object)
	}
	call("prepare_dataset", object{"source_key": "unknown"}, true)
	call("prepare_dataset", object{"source_key": "streets", "url": "https://example.org"}, true)
	if os.Getenv("CIVIC_LIVE_NETWORK") != "1" {
		return
	}
	portal := call("search_portal", object{"query": "bicing", "limit": 4}, false)
	if portal["total"].(float64) < 2 {
		t.Fatal("expected Bicing packages")
	}
	q := object{"source_key": "bicing-info-2025-04"}
	result := call("prepare_dataset", q, false)
	cached := call("prepare_dataset", q, false)
	if result["matches_pin"] != true || result["status"] != "installed" || cached["status"] != "cached" || result["snapshot_id"] != cached["snapshot_id"] {
		t.Fatal(result, cached)
	}
	t.Logf("CKAN packages %v, installed and verified cache hit for %v", portal["total"], result["snapshot_id"])
}

func TestBarcelonaPackStdio(t *testing.T) {
	store := os.Getenv("CIVIC_PACK_STORE")
	if store == "" {
		t.Skip("set CIVIC_PACK_STORE to the audited store with street, address and landmark snapshots")
	}
	bin := binaries(t)
	var lookup, receipt object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		source := func(k string) any {
			matches := call("discover_sources", object{"query": k})["matches"].([]any)
			for _, m := range matches {
				v := m.(object)
				if v["source_key"] == k && v["pinned_snapshot_id"] != nil {
					return v["pinned_snapshot_id"]
				}
			}
			t.Fatalf("no pinned snapshot for %s", k)
			return nil
		}
		addr := call("resolve_place", object{"query": "Passeig de Gràcia 43"})
		if addr["status"] != "resolved" {
			t.Fatal(addr)
		}
		plan := call("plan_query", object{"question": "шум и Bicing в апреле 2025", "place": "Passeig de Gràcia 43", "radius_m": 500})
		if plan["status"] != "ready" || plan["tool"] != "join_sources" {
			t.Fatal(plan)
		}
		args := plan["arguments"].(object)
		actual := call("join_sources", args)
		if actual["buckets"] != 720.0 || actual["joint_buckets"] != 720.0 {
			t.Fatalf("unexpected coverage %v / %v", actual["joint_buckets"], actual["buckets"])
		}
		area := call("get_geojson", object{"snapshot_id": source("bicing-info-2025-04"), "at": "2025-04-15T12:00:00+02:00", "lat": args["lat"], "lon": args["lon"], "radius_m": 500, "limit": 5})
		if area["type"] != "FeatureCollection" || len(area["features"].([]any)) != 5 {
			t.Fatal(area["matched"])
		}
		diff := call("diff_versions", object{"before_snapshot_id": source("gauge-sites-2024"), "after_snapshot_id": source("gauge-sites-2025"), "key_columns": []string{"Id_aforament"}, "trim_key_space": true})
		counts := diff["rows"].(object)
		if counts["added"] != 55.0 || counts["removed"] != 12.0 || counts["modified"] != 507.0 || counts["unchanged"] != 319.0 {
			t.Fatal("gauge diff does not match independent keyed counts")
		}
		lookup = object{"evidence_id": diff["evidence_id"]}
		receipt = call("get_evidence", lookup)
		if !reflect.DeepEqual(receipt["diff"], diff) {
			t.Fatal("diff replay mismatch")
		}
		t.Logf("joint %v/%v, mapped %v, diff digest %v", actual["joint_buckets"], actual["buckets"], area["matched"], receipt["result_sha256"])
	})
	path := filepath.Join(t.TempDir(), "evidence.zip")
	exported := cli(t, bin, store, lookup, "export_evidence", "-out", path)
	restored := filepath.Join(t.TempDir(), "restored")
	imported := cli(t, bin, restored, nil, "import_evidence", "-archive", path)
	if !reflect.DeepEqual(imported, exported) {
		t.Fatal("summary changed")
	}
	compareStdio(t, bin, restored, func(call func(string, object) object) {
		if !reflect.DeepEqual(call("get_evidence", lookup), receipt) {
			t.Fatal("restored receipt changed")
		}
	})
}
