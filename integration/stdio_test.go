// Package integration_test exercises installed behavior through subprocesses only.
package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

type object = map[string]any

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func binaries(t *testing.T) string {
	if bin := os.Getenv("CIVIC_BIN"); bin != "" {
		return bin
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", dir, "../cmd/civic", "../cmd/civic-data-mcp")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return dir
}

func cli(t *testing.T, bin, store string, input object, args ...string) object {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), filepath.Join(bin, "civic"), append([]string{"-store", store}, args...)...)
	if input != nil {
		b, err := json.Marshal(input)
		check(t, err)
		cmd.Stdin = bytes.NewReader(b)
	}
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	check(t, err)
	var result object
	check(t, json.Unmarshal(out, &result))
	return result
}

// Start a new server each time. The second session resolves the first
// session's receipt before calling get_coverage, ruling out in-memory replay.
func session(t *testing.T, bin, store string, query, coverage, evidence object, restart bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "civic-data-mcp"), "-store", store)
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "civic-test", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	check(t, err)
	defer func() {
		if err := s.Close(); err != nil || cmd.ProcessState == nil || !cmd.ProcessState.Success() {
			t.Errorf("stdio shutdown: %v, state %v", err, cmd.ProcessState)
		}
	}()
	t.Logf("negotiated MCP %s", s.InitializeResult().ProtocolVersion)
	list, err := s.ListTools(ctx, nil)
	check(t, err)
	found := map[string]bool{}
	for _, tool := range list.Tools {
		in, _ := tool.InputSchema.(object)
		out, _ := tool.OutputSchema.(object)
		found[tool.Name] = in["type"] == "object" && in["additionalProperties"] == false && out["type"] == "object"
	}
	if len(list.Tools) != 89 || !found["read_geopackage"] || !found["join_geopackages"] || !found["audit_resources"] || !found["answer_panel"] || found["acquire_resources"] || !found["list_archive_permissions"] || !found["check_archive_permission"] || found["record_archive_permission"] || !found["find_source_alternatives"] || found["search_source_alternatives"] || !found["find_missing_sources"] || !found["read_source_package"] || found["search_missing_sources"] || found["build_source_package"] || !found["read_archive_image"] || !found["compare_orthophotos"] || !found["read_cadastre"] || !found["search_timeline"] || !found["inspect_sample"] || !found["list_archives"] || !found["lookup_street_names"] || !found["search_newspapers"] || !found["search_history"] || !found["search_archive"] || found["capture_archive"] || !found["find_source"] || !found["select_source"] || !found["source_history"] || !found["semantic_catalog"] || !found["audit_equivalence"] || !found["compare_territories"] || !found["find_factors"] || !found["discover_apis"] || !found["route_transit"] || !found["execute_plan"] || !found["answer_query"] || !found["search"] || !found["analyze_series"] || !found["read_catalog_expansion"] || !found["assess_join_quality"] || !found["read_catalog_matrix"] || !found["aggregate_table"] || !found["check_compatibility"] || !found["doctor"] || !found["read_traffic"] || !found["read_mobility_flows"] || !found["read_mobility_gauges"] || !found["get_research_quality"] || !found["get_research_coverage"] || !found["read_research_panel"] || !found["join_gtfs_context"] || !found["gtfs_route_reliability"] || !found["match_gtfs_rt"] || !found["get_gtfs_history"] || !found["read_gtfs_schedule"] || !found["list_gtfs_schedules"] || !found["list_gtfs_rt"] || !found["read_gtfs_rt"] || !found["search_idescat"] || !found["read_idescat"] || !found["plan_idescat_join"] || !found["get_portal_history"] || !found["plan_portal_join"] || !found["search_portal_catalog"] || !found["profile_portal"] || !found["join_portals"] || !found["replay_portal"] || !found["list_cities"] || !found["resolve_place"] || !found["plan_query"] || !found["diff_versions"] || !found["get_geojson"] || !found["discover_sources"] || !found["join_sources"] || !found["query_data"] || !found["describe_dataset"] || !found["compare_periods"] || !found["get_weather_coverage"] || !found["query_spatial"] || !found["search_datasets"] || !found["get_station_history"] || !found["get_coverage"] || !found["get_evidence"] {
		t.Fatalf("unexpected tool surface or missing schemas: %v", found)
	}

	call := func(name string, args object) *mcp.CallToolResult {
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		check(t, err)
		return res
	}
	compare := func(name string, args, want object) {
		res := call(name, args)
		var fallback object
		if len(res.Content) != 1 {
			t.Fatalf("missing text content for %s", name)
		}
		check(t, json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &fallback))
		if res.IsError || !reflect.DeepEqual(res.StructuredContent, want) || !reflect.DeepEqual(fallback, want) {
			b, _ := json.Marshal(res)
			t.Fatalf("%s: MCP %s, CLI %v", name, b, want)
		}
	}
	lookup := object{"evidence_id": coverage["evidence_id"]}
	if restart {
		compare("get_evidence", lookup, evidence)
		compare("get_coverage", query, coverage)
		return
	}
	compare("get_coverage", query, coverage)
	compare("get_evidence", lookup, evidence)
	invalid := maps.Clone(query)
	invalid["url"] = "forbidden"
	if !call("get_coverage", invalid).IsError {
		t.Fatal("schema accepted an extra argument")
	}
	outside := maps.Clone(query)
	outside["start"], outside["end"] = "2024-01-01T00:00:00+01:00", "2024-01-01T01:00:00+01:00"
	res := call("get_coverage", outside)
	if !res.IsError || len(res.Content) != 1 {
		t.Fatal("expected tool error")
	}
	var got, want object
	check(t, json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &got))
	invalidJSON, err := json.Marshal(outside)
	check(t, err)
	c := exec.CommandContext(ctx, filepath.Join(bin, "civic"), "-store", store, "get_coverage")
	c.Stdin = bytes.NewReader(invalidJSON)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	if c.Run() == nil {
		t.Fatal("CLI accepted out-of-range request")
	}
	check(t, json.Unmarshal(stderr.Bytes(), &want))
	if got["code"] != "outside_coverage" || !reflect.DeepEqual(got, want) {
		t.Fatalf("MCP error %v CLI error %v", got, want)
	}
}

func replay(t *testing.T, bin, store string, id any, start, end string) object {
	t.Helper()
	query := object{"snapshot_id": id, "timezone": "Europe/Madrid", "start": start, "end": end, "grain": "hour"}
	coverage := cli(t, bin, store, query, "get_coverage")
	eid, ok := coverage["evidence_id"].(string)
	if !ok || eid == "" || coverage["snapshot_id"] != id {
		t.Fatalf("missing coverage identifiers: %v", coverage)
	}
	evidence := cli(t, bin, store, object{"evidence_id": eid}, "get_evidence")
	if evidence["evidence_id"] != eid || evidence["snapshot_id"] != id || evidence["source"] == nil || evidence["result_sha256"] == nil {
		t.Fatalf("incomplete evidence: %v", evidence)
	}
	session(t, bin, store, query, coverage, evidence, false)
	session(t, bin, store, query, coverage, evidence, true)
	return coverage
}

func TestSyntheticStdio(t *testing.T) {
	bin, store, dir := binaries(t), t.TempDir(), t.TempDir()
	check(t, fixture.Write(dir, fixture.Rows))
	archive, manifest := filepath.Join(dir, fixture.Stem+".zip"), filepath.Join(dir, "inputs.json")
	id := cli(t, bin, store, nil, "import", "-manifest", manifest, "-archive", archive, "-month", "2026-01")["snapshot_id"]
	check(t, os.Remove(archive))
	check(t, os.Remove(manifest))
	got := replay(t, bin, store, id, "2026-01-02T00:00:00+01:00", "2026-01-02T02:00:00+01:00")
	if got["excluded"].(object)["outside_window"] != 1.0 || got["rows"] != 4.0 || got["reporting_ids"] != 2.0 || got["occupied_hours"] != 2.0 || got["occupied_id_hours"] != 3.0 || got["possible_id_hours"] != 4.0 {
		t.Fatalf("wrong synthetic coverage: %v", got)
	}
}

func TestAprilReference(t *testing.T) {
	path := os.Getenv("CIVIC_REFERENCE")
	if path == "" {
		t.Skip("set CIVIC_REFERENCE to the independent coverage.json to enable the private check")
	}
	data, err := os.ReadFile(path)
	check(t, err)
	var ref struct {
		Noise struct{ Rows, IDs, Hours, IDHours int } `json:"noise_numeric"`
		Clock object                                  `json:"noise_clock"`
	}
	check(t, json.Unmarshal(data, &ref))
	bin := binaries(t)
	store, id := os.Getenv("CIVIC_STORE"), os.Getenv("CIVIC_SNAPSHOT")
	if store == "" && id == "" {
		store = t.TempDir()
		result := cli(t, bin, store, nil, "import", "-manifest", os.Getenv("CIVIC_MANIFEST"), "-archive", os.Getenv("CIVIC_ARCHIVE"), "-month", "2025-04")
		id, _ = result["snapshot_id"].(string)
	}
	if store == "" || id == "" {
		t.Fatal("need both CIVIC_STORE and CIVIC_SNAPSHOT for prepared replay")
	}
	start, err := time.Parse(time.RFC3339, "2025-04-01T00:00:00+02:00")
	check(t, err)
	end, err := time.Parse(time.RFC3339, "2025-05-01T00:00:00+02:00")
	check(t, err)
	got := replay(t, bin, store, id, start.Format(time.RFC3339), end.Format(time.RFC3339))
	n := ref.Noise
	for key, want := range map[string]int{
		"rows": n.Rows, "reporting_ids": n.IDs, "occupied_hours": n.Hours,
		"occupied_id_hours": n.IDHours, "possible_id_hours": n.IDs * int(end.Sub(start)/time.Hour),
	} {
		if want <= 0 || got[key] != float64(want) {
			t.Errorf("%s = %v, reference %d", key, got[key], want)
		}
	}
	clock, _ := got["clock"].(object)
	for _, key := range []string{"local_z_ids", "local_z_rows", "total", "unequal_instants"} {
		if ref.Clock[key] == nil || clock[key] != ref.Clock[key] {
			t.Errorf("clock.%s = %v, reference %v", key, clock[key], ref.Clock[key])
		}
	}
	t.Logf("coverage %v", got)
}
