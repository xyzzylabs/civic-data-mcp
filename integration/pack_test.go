package integration_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	// Verify the operator gates before opening the online stdio session.
	http := exec.CommandContext(ctx, filepath.Join(bin, "civic-data-mcp"), "-online", "-store", store, "-http", "127.0.0.1:41238")
	http.Env = append(os.Environ(), "CIVIC_MCP_TOKEN=")
	if out, err := http.CombinedOutput(); err == nil || !strings.Contains(string(out), "-http requires an offline profile") {
		t.Fatalf("online HTTP guard: %s (%v)", out, err)
	}
	export := exec.CommandContext(ctx, filepath.Join(bin, "civic"), "-online", "-store", store, "export_result", "-tool", "acquire_source", "-format", "csv", "-out", filepath.Join(store, "out.csv"))
	if out, err := export.CombinedOutput(); err == nil || !strings.Contains(string(out), "export_result requires offline mode") {
		t.Fatalf("online export guard: %s (%v)", out, err)
	}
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
		if tool.Annotations == nil {
			t.Fatalf("missing MCP annotations for %s", tool.Name)
		}
		if a := tool.Annotations; (slices.Contains([]string{"search_source_alternatives", "search_missing_sources", "search_events_online", "search_archive_images", "capture_archive_image", "search_orthophotos", "capture_orthophoto", "capture_cadastre"}, tool.Name) || tool.Name == "acquire_resources" || tool.Name == "acquire_source" || tool.Name == "capture_archive" || tool.Name == "capture_newspaper") && (a.OpenWorldHint == nil || !*a.OpenWorldHint || a.DestructiveHint == nil || *a.DestructiveHint) {
			t.Fatal("expected additive public acquisition")
		}
		if a := tool.Annotations; tool.Name == "search_ahcb" || tool.Name == "search_uab_press" {
			if !a.ReadOnlyHint || a.OpenWorldHint == nil || !*a.OpenWorldHint {
				t.Fatalf("incorrect online search hints: %s", tool.Name)
			}
		}
		if a := tool.Annotations; tool.Name == "build_source_package" && (a.OpenWorldHint == nil || *a.OpenWorldHint || a.DestructiveHint == nil || *a.DestructiveHint || !a.IdempotentHint) {
			t.Fatal("expected additive local package write")
		}
		hints[tool.Name] = tool.Annotations.ReadOnlyHint
	}
	if len(hints) != 113 {
		t.Fatalf("got %d online tools, expected 113", len(hints))
	}
	writers := []string{"build_source_package", "search_source_alternatives", "search_missing_sources", "search_events_online", "search_archive_images", "capture_archive_image", "search_orthophotos", "capture_orthophoto", "capture_cadastre", "prepare_dataset", "capture_portal", "acquire_resources", "acquire_source", "prepare_gtfs", "capture_gtfs", "capture_archive", "capture_newspaper"}
	for _, name := range writers {
		if read, ok := hints[name]; !ok || read {
			t.Fatalf("expected %s with readOnlyHint=false", name)
		}
	}
	for name, read := range hints {
		if !read && !slices.Contains(writers, name) {
			t.Fatalf("unexpected store writer %s", name)
		}
	}
	for _, name := range []string{
		"search_portal", "query_portal", "replay_portal", "profile_portal",
		"join_portals", "search_portal_catalog", "plan_portal_join", "get_portal_history",
		"plan_idescat_join", "search_idescat", "read_idescat", "list_gtfs_rt",
		"read_gtfs_rt", "get_gtfs_history", "match_gtfs_rt", "find_source",
		"search_ahcb", "search_uab_press", "list_archives", "search_archive", "search_history", "search_timeline", "search_newspapers", "lookup_street_names", "inspect_sample",
		"select_source", "source_history", "semantic_catalog", "audit_equivalence",
		"transit_isochrone", "match_indicators", "discover_apis", "audit_resources", "answer_panel", "read_geopackage", "join_geopackages", "find_factors",
		"answer_query", "search", "pivot_table", "read_catalog_expansion",
		"assess_join_quality", "read_catalog_matrix", "aggregate_table", "check_compatibility",
		"doctor", "read_traffic", "read_mobility_flows", "read_mobility_gauges",
		"get_research_quality", "get_research_coverage", "read_research_panel", "join_gtfs_context",
		"gtfs_route_reliability",
	} {
		if !hints[name] {
			t.Fatalf("expected %s with readOnlyHint=true", name)
		}
	}
	guide, err := s.ReadResource(ctx, &mcp.ReadResourceParams{URI: "civic://server/guide"})
	check(t, err)
	if len(guide.Contents) != 1 || !strings.Contains(guide.Contents[0].Text, "acquire_source") || !strings.Contains(guide.Contents[0].Text, "dry_run") {
		t.Fatal("online guide must describe sample acquisition and preview")
	}
	prompt, err := s.GetPrompt(ctx, &mcp.GetPromptParams{Name: "choose_source", Arguments: map[string]string{"question": "CAT112 incidents in Castelldefels"}})
	check(t, err)
	instruction := prompt.Messages[0].Content.(*mcp.TextContent).Text
	if !strings.Contains(instruction, "find_source") || strings.Contains(instruction, "acquire_source") {
		t.Fatal("choose_source must stay read-only in online sessions")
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
	call("acquire_resources", object{"url": "https://example.org"}, true)
	call("acquire_source", object{}, true)
	call("acquire_source", object{"question": "CAT112 incidents in Castelldefels", "dry_run": true, "url": "https://example.org"}, true)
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
