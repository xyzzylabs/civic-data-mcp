package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

// Inspect the actual build graph. A hidden tool could still pull the entire
// regional catalog into an otherwise empty server through a transitive import.
func TestUniversalDependencies(t *testing.T) {
	const project = "github.com/xyzzylabs/civic-data-mcp/"
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "../cmd/civic-universal", "../cmd/civic-universal-mcp")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("dependency scan: %v\n%s", err, out)
	}
	for _, name := range strings.Fields(string(out)) {
		pkg, local := strings.CutPrefix(name, project)
		if !local || strings.HasPrefix(pkg, "internal/core/") {
			continue
		}
		switch pkg {
		case "cmd/civic-universal", "cmd/civic-universal-mcp", "internal/universal", "internal/module", "internal/stdio", "internal/version", "internal/workflow":
		default:
			t.Errorf("universal host links %s", pkg)
		}
	}
}

var providerTools = map[string][]string{
	"archives":     {"list_archives", "search_archive", "search_history", "search_timeline", "read_archive_image", "list_archive_permissions", "check_archive_permission", "find_source_alternatives", "find_missing_sources", "read_source_package", "search_newspapers", "lookup_street_names"},
	"indicators":   {"inspect_sample", "semantic_catalog", "audit_equivalence", "find_source", "select_source", "source_history", "list_indicators", "match_indicators", "compare_territories"},
	"resources":    {"audit_resources", "read_geopackage", "join_geopackages", "answer_panel"},
	"sourcedir":    {"discover_apis", "list_directories"},
	"transportnet": {"route_transit", "transit_isochrone", "analyze_accessibility"},
	"factors":      {"find_factors"},
	"explore":      {"search", "list_categories", "related_datasets", "recommend_sources", "preview_dataset"},
	"analytics":    {"analyze_table", "pivot_table", "analyze_series", "compare_groups"},
	"barcelona":    {"read_traffic", "read_mobility_gauges", "get_coverage", "get_station_history", "get_observation_evidence"},
	"catalonia":    {"compare_orthophotos", "read_idescat", "search_idescat", "plan_idescat_join", "list_catalonia_municipalities"},
	"spain":        {"read_cadastre", "read_mobility_flows", "list_gtfs_rt", "list_gtfs_schedules", "read_gtfs_schedule", "read_gtfs_rt", "match_gtfs_rt", "get_gtfs_history", "gtfs_route_reliability"},
	"weather":      {"get_weather_coverage", "get_weather_evidence"},
	"spatial":      {"compare_periods", "query_spatial", "join_sources", "resolve_place", "get_geojson", "join_gtfs_context", "get_spatial_evidence"},
	"portals":      {"replay_portal", "read_catalog_expansion", "assess_join_quality", "read_catalog_matrix", "search_portal_catalog", "get_portal_history", "plan_portal_join", "check_compatibility", "profile_portal", "join_portals"},
	"research":     {"get_research_quality", "get_research_coverage", "read_research_panel"},
	"discovery":    {"list_cities", "discover_sources", "search_datasets"},
	"native":       {"describe_dataset", "query_data", "diff_versions"},
	"evidence":     {"get_evidence"},
	"planner":      {"plan_query"},
	"diagnostics":  {"doctor"},
}

func universalBin(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv("CIVIC_UNIVERSAL_BIN"); bin != "" {
		p, err := filepath.Abs(bin)
		check(t, err)
		return p
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "modules")
	check(t, os.Mkdir(dest, 0700))
	args := []string{"build", "-o", dest, "../cmd/civic-universal", "../cmd/civic-universal-mcp"}
	for name := range providerTools {
		args = append(args, "../cmd/civic-"+name)
	}
	if out, err := exec.CommandContext(t.Context(), "go", args...).CombinedOutput(); err != nil {
		t.Fatalf("universal build: %v\n%s", err, out)
	}
	check(t, os.Rename(filepath.Join(dest, "civic-universal"), filepath.Join(dir, "civic")))
	check(t, os.Rename(filepath.Join(dest, "civic-universal-mcp"), filepath.Join(dir, "civic-data-mcp")))
	return dir
}

type universalSession struct {
	bin, store string
	opts       []string
	client     *mcp.ClientSession
}

func (s universalSession) call(t *testing.T, name string, q object) object {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	res, err := s.client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: q})
	check(t, err)
	if res.IsError || len(res.Content) != 1 {
		t.Fatalf("%s failed over MCP: %v", name, res.Content)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s returned non-text content", name)
	}
	var fallback object
	check(t, json.Unmarshal([]byte(text.Text), &fallback))
	want := cli(t, s.bin, s.store, q, append(s.opts, name)...)
	if !reflect.DeepEqual(res.StructuredContent, want) || !reflect.DeepEqual(fallback, want) {
		t.Fatalf("%s: CLI and MCP responses differ", name)
	}
	return want
}

// Send the same flags to the CLI and a real stdio client. Compare schemas as
// JSON objects so map key order and tool registration order are immaterial.
func openUniversal(t *testing.T, bin, store string, names []string, flags ...string) universalSession {
	t.Helper()
	hashes := map[string]string{}
	var opts []string
	for _, name := range names {
		path := filepath.Join(bin, "modules", "civic-"+name)
		raw, err := os.ReadFile(path)
		check(t, err)
		hashes[name] = fmt.Sprintf("%x", sha256.Sum256(raw))
		if !slices.Contains(flags, "-module-lock") {
			opts = append(opts, "-module", path)
		}
	}
	opts = append(opts, flags...)
	args := append([]string{"-store", store}, opts...)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	// CommandTransport closes stdin during cleanup after the test context
	// expires. Keep the process alive until the SDK sends that shutdown.
	cmd := exec.Command(filepath.Join(bin, "civic-data-mcp"), args...)
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "universal-test", Version: "1"}, nil)
	conn, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	check(t, err)
	t.Cleanup(func() {
		if err := conn.Close(); err != nil || cmd.ProcessState == nil || !cmd.ProcessState.Success() {
			t.Errorf("stdio shutdown: %v (%v)", err, cmd.ProcessState)
		}
	})
	list, err := conn.ListTools(ctx, nil)
	check(t, err)
	out, err := exec.CommandContext(ctx, filepath.Join(bin, "civic"), append(args, "schemas")...).Output()
	check(t, err)
	var schemas []mcp.Tool
	check(t, json.Unmarshal(out, &schemas))
	byName := map[string]mcp.Tool{}
	for _, v := range schemas {
		byName[v.Name] = v
	}
	want := 3 // list_modules, read_table and aggregate_table
	for _, name := range names {
		want += len(providerTools[name])
		if name == "planner" {
			want += 2 // execute_plan and answer_query
		}
	}
	if len(list.Tools) != want || len(schemas) != want || len(byName) != want {
		t.Fatalf("tools with %v: got %d MCP, %d CLI, %d unique, want %d", names, len(list.Tools), len(schemas), len(byName), want)
	}
	seen := map[string]bool{}
	for _, v := range list.Tools {
		ref, ok := byName[v.Name]
		if !ok || seen[v.Name] || v.Annotations == nil || !v.Annotations.ReadOnlyHint {
			t.Fatalf("unregistered, duplicate or writable MCP tool %s", v.Name)
		}
		if v.Description == "" || ref.Description != v.Description || v.InputSchema == nil || v.OutputSchema == nil ||
			!reflect.DeepEqual(ref.InputSchema, v.InputSchema) || !reflect.DeepEqual(ref.OutputSchema, v.OutputSchema) {
			t.Fatalf("unexpected tool or schema mismatch: %s", v.Name)
		}
		seen[v.Name] = true
	}
	for _, name := range []string{"list_modules", "read_table", "aggregate_table"} {
		if !seen[name] {
			t.Fatalf("missing builtin %s", name)
		}
	}
	for _, host := range []string{"execute_plan", "answer_query"} {
		if seen[host] != slices.Contains(names, "planner") {
			t.Fatalf("host tool %s not scoped to planner", host)
		}
	}
	if seen["search_uab_press"] || seen["search_ahcb"] || seen["index_newspapers"] || seen["fetch_uab_press"] || seen["import_uab_press"] || seen["capture_newspaper"] || seen["import_newspaper"] || seen["import_table"] || seen["capture_portal"] || seen["build_source_package"] || seen["search_source_alternatives"] || seen["search_missing_sources"] || seen["capture_archive"] || seen["acquire_source"] || seen["export_result"] {
		t.Fatal("operator command exposed over MCP")
	}
	for region, tools := range providerTools {
		for _, tool := range tools {
			if seen[tool] != slices.Contains(names, region) {
				t.Fatalf("unexpected %s availability with %v", tool, names)
			}
		}
	}
	s := universalSession{bin, store, opts, conn}
	inventory := s.call(t, "list_modules", object{})
	modules, ok := inventory["modules"].([]any)
	if !ok || len(modules) != len(names) || inventory["protocol"] != "civic-module/v1" {
		t.Fatal("unexpected module inventory", inventory)
	}
	for i, v := range modules {
		m := v.(object)
		name := names[i]
		version, _ := m["version"].(string)
		if m["name"] != name || m["sha256"] != hashes[name] || version == "" {
			t.Fatalf("wrong module identity: %v", m)
		}
		if len(m["tools"].([]any)) != len(providerTools[name]) {
			t.Fatalf("unexpected tool count for %s", name)
		}
		for _, tool := range providerTools[name] {
			if !slices.Contains(m["tools"].([]any), any(tool)) {
				t.Fatalf("module missing %s", tool)
			}
		}
	}
	return s
}

func checkSourceSelectionGuide(t *testing.T, s universalSession, enabled bool) {
	t.Helper()
	guide, err := s.client.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "civic://server/guide"})
	check(t, err)
	if len(guide.Contents) != 1 {
		t.Fatal("missing server guide")
	}
	for _, name := range []string{"find_source", "select_source"} {
		if strings.Contains(guide.Contents[0].Text, name) != enabled {
			t.Fatalf("%s guide does not match the enabled provider", name)
		}
		schema, err := s.client.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "civic://server/tool/" + name})
		if !enabled {
			if err == nil {
				t.Fatalf("%s schema exposed without the indicators provider", name)
			}
			continue
		}
		check(t, err)
		if len(schema.Contents) != 1 {
			t.Fatalf("missing %s schema", name)
		}
		var tool mcp.Tool
		check(t, json.Unmarshal([]byte(schema.Contents[0].Text), &tool))
		if tool.Name != name || tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Fatalf("invalid %s schema", name)
		}
	}
	_, err = s.client.GetPrompt(t.Context(), &mcp.GetPromptParams{Name: "choose_source", Arguments: map[string]string{"question": "electricity consumption"}})
	if (err == nil) != enabled {
		t.Fatalf("choose_source availability does not match the indicators provider: %v", err)
	}
}

func TestUniversalStdio(t *testing.T) {
	bin, store := universalBin(t), t.TempDir()
	t.Run("embeddedPacks", func(t *testing.T) {
		// Check the installed files as well as the dependency graph. A
		// directory listing from an unselected module must stay out of the hosts.
		girona, err := os.ReadFile("../internal/packs/catalonia/girona.json")
		check(t, err)
		bcn, err := os.ReadFile("../internal/packs/barcelona.json")
		check(t, err)
		executables := []string{"civic", "civic-data-mcp"}
		for name := range providerTools {
			executables = append(executables, "modules/civic-"+name)
		}
		for _, name := range executables {
			raw, err := os.ReadFile(filepath.Join(bin, name))
			check(t, err)
			if bytes.Contains(raw, girona) || bytes.Contains(raw, bcn) {
				t.Fatalf("unexpected embedded regional pack in %s", name)
			}
		}
	})
	path := filepath.Join(t.TempDir(), "observations.csv")
	data := []byte("site_id,value\n01,0.10\n01,0.2\n02,\n")
	check(t, os.WriteFile(path, data, 0600))
	pin := object{"dataset_id": "sites", "format": "csv", "url": "https://example.org/sites", "access_date": "2024-06-01", "sha256": fmt.Sprintf("%x", sha256.Sum256(data))}
	id := cli(t, bin, store, pin, "import_table", "-archive", path)["table_id"]
	t.Run("independent table providers", func(t *testing.T) {
		s := openUniversal(t, bin, store, []string{"explore", "analytics"})
		preview := s.call(t, "preview_dataset", object{"table_id": id, "limit": 1})
		if len(preview["rows"].([]any)) != 1 {
			t.Fatal("missing table preview")
		}
		stats := s.call(t, "analyze_table", object{"table_id": id, "value": "value"})
		if len(stats["rows"].([]any)) != 1 {
			t.Fatal("missing table statistics")
		}
	})
	t.Run("standalone", func(t *testing.T) {
		s := openUniversal(t, bin, store, nil)
		checkSourceSelectionGuide(t, s, false)
		q := object{"table_id": id, "limit": 1, "columns": []string{"site_id"}}
		page := s.call(t, "read_table", q)
		if page["total_rows"] != 3.0 || page["next_offset"] != 1.0 || !reflect.DeepEqual(page["rows"], []any{object{"site_id": "01"}}) {
			t.Fatal("wrong CSV projection", page)
		}
		agg := s.call(t, "aggregate_table", object{"table_id": id, "value": "value", "group_by": []string{"site_id"}})
		if agg["selected_rows"] != 3.0 || agg["numeric"].(object)["sum"] != "0.3" || agg["numeric"].(object)["missing"] != 1.0 {
			t.Fatal("wrong CSV aggregate", agg)
		}
		for _, name := range []string{"read_traffic", "import_table", "unknown"} {
			res, err := s.client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: object{}})
			if err == nil && !res.IsError {
				t.Fatalf("unregistered tool %s executed", name)
			}
		}
		q["module"] = filepath.Join(bin, "modules", "civic-spain")
		res, err := s.client.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_table", Arguments: q})
		if err == nil && !res.IsError {
			t.Fatal("MCP arguments allowed operator flags")
		}
		s.call(t, "list_modules", object{})
	})
	for _, modules := range [][]string{{"barcelona"}, {"catalonia"}, {"spain"}, {"weather"}, {"spatial"}, {"research"}, {"portals"}, {"discovery"}, {"native"}, {"evidence"}, {"planner"}, {"diagnostics"}, {"explore"}, {"analytics"}, {"transportnet"}, {"resources"}, {"sourcedir"}, {"indicators"}, {"archives"}, {"factors"}, {"spain", "barcelona", "catalonia"}} {
		t.Run(strings.Join(modules, "+"), func(t *testing.T) {
			s := openUniversal(t, bin, store, modules)
			if slices.Contains(modules, "indicators") {
				checkSourceSelectionGuide(t, s, true)
			}
			if slices.Contains(modules, "catalonia") {
				got := s.call(t, "list_catalonia_municipalities", object{})
				if len(got["municipalities"].([]any)) != 0 {
					t.Fatal("unexpected automatic pack activation")
				}
			}
			if slices.Contains(modules, "spain") {
				got := s.call(t, "list_gtfs_rt", object{})
				if len(got["feeds"].([]any)) < 1 {
					t.Fatal("missing rail feeds")
				}
			}
			if slices.Contains(modules, "barcelona") {
				var q object
				readPortalFixture(t, "../examples/traffic/trams.json", &q)
				res, err := s.client.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_traffic", Arguments: q})
				check(t, err)
				if !res.IsError || len(res.Content) != 1 {
					t.Fatal("empty store accepted a traffic snapshot")
				}
				// A failed provider lookup cannot break a host operation.
				s.call(t, "read_table", object{"table_id": id, "limit": 1})
			}
		})
	}
	t.Run("observations", func(t *testing.T) {
		full, root, dir := binaries(t), t.TempDir(), t.TempDir()
		check(t, fixture.Write(dir, fixture.Rows))
		id := cli(t, full, root, nil, "import", "-manifest", filepath.Join(dir, "inputs.json"),
			"-archive", filepath.Join(dir, fixture.Stem+".zip"), "-month", "2026-01")["snapshot_id"]
		// A separate table root exercises routing for nested evidence reads.
		s := openUniversal(t, bin, store, []string{"barcelona"}, "-module-store", "barcelona="+root)
		verify := func(t *testing.T, tool, key string, q object) object {
			t.Helper()
			got := s.call(t, tool, q)
			if !reflect.DeepEqual(got, cli(t, full, root, q, tool)) {
				t.Fatalf("module changed %s", tool)
			}
			lookup := object{"evidence_id": got["evidence_id"]}
			receipt := s.call(t, "get_observation_evidence", lookup)
			if !reflect.DeepEqual(receipt[key], got) || !reflect.DeepEqual(receipt, cli(t, full, root, lookup, "get_evidence")) {
				t.Fatalf("evidence changed for %s", tool)
			}
			return got
		}
		got := verify(t, "get_coverage", "result", object{"snapshot_id": id, "timezone": "Europe/Madrid", "grain": "hour",
			"start": "2026-01-02T00:00:00+01:00", "end": "2026-01-02T02:00:00+01:00"})
		if got["rows"] != 4.0 || got["occupied_id_hours"] != 3.0 {
			t.Fatal("unexpected noise coverage")
		}
		t.Run("bicing", func(t *testing.T) {
			if _, err := exec.LookPath("bsdtar"); err != nil {
				t.Skip("requires bsdtar with 7z support")
			}
			info := importBicing(t, full, root, "INFORMACIO", `station_id,name,physical_configuration,lat,lon,altitude,address,cross_street,post_code,capacity,is_charging_station,short_name,nearby_distance,x_ride_code_support,rental_uris,is_valet_station,last_updated,ttl,V1
11,Test,ELECTRICBIKESTATION,41.4,2.1,1,NA,NA,NA,8,TRUE,11,1000,TRUE,NA,NA,1767308400,0,NA
11,Test,ELECTRICBIKESTATION,41.401,2.1,1,NA,NA,NA,8,TRUE,11,1000,TRUE,NA,NA,1767308700,0,NA
`)
			history := verify(t, "get_station_history", "history", object{"snapshot_id": info, "station_id": "11"})
			if history["moved_over_25m"] != 1.0 || len(history["runs"].([]any)) != 2 {
				t.Fatal("unexpected station history")
			}
		})
	})
	t.Run("startup", func(t *testing.T) {
		mod := filepath.Join(bin, "modules", "civic-spain")
		wd, err := os.Getwd()
		check(t, err)
		rel, err := filepath.Rel(wd, mod)
		check(t, err)
		for _, args := range [][]string{
			{"-module", mod, "-module", mod, "schemas"},
			{"-module", rel, "schemas"},
			{"-module", filepath.Join(bin, "absent"), "schemas"},
			{"-module-store", "spain=" + store, "schemas"},
			{"unknown"},
		} {
			cmd := exec.CommandContext(t.Context(), filepath.Join(bin, "civic"), append([]string{"-store", store}, args...)...)
			cmd.Stdin = strings.NewReader("{}")
			if stdout, err := cmd.Output(); err == nil || len(stdout) != 0 {
				t.Fatalf("accepted invalid request %v", args)
			}
		}
	})
}

// Reuse the read-only 0.31 audit tree. One server session reads a local
// Parquet file and three modules, each with a separate operator-bound store.
// Compare all JSON fields, including old evidence and output digests.
func TestUniversalRealStdio(t *testing.T) {
	audit := os.Getenv("CIVIC_UNIVERSAL_AUDIT")
	if audit == "" {
		t.Skip("set CIVIC_UNIVERSAL_AUDIT to the private audit root")
	}
	audit, err := filepath.Abs(audit)
	check(t, err)
	legacy := filepath.Join(audit, "..", "bin", "0.31.0")
	bin := universalBin(t)
	tables := filepath.Join(audit, "qa030", "store")
	barcelona := filepath.Join(audit, "mobility-2024-04", "store")
	catalonia := filepath.Join(audit, "idescat-coverage", "store")
	spain := filepath.Join(audit, "mitms-2024-04-01", "store")
	all := openUniversal(t, bin, tables, []string{"barcelona", "catalonia", "spain"},
		"-module-store", "barcelona="+barcelona,
		"-module-store", "catalonia="+catalonia,
		"-module-store", "spain="+spain)
	verify := func(tool, store, path string) object {
		t.Helper()
		var q object
		readPortalFixture(t, path, &q)
		got := all.call(t, tool, q)
		old := cli(t, legacy, store, q, tool)
		if !reflect.DeepEqual(old, got) {
			t.Fatalf("%s changed from 0.31.0", tool)
		}
		t.Log(tool, "matches 0.31.0")
		return got
	}
	roads := verify("read_traffic", barcelona, "../examples/traffic/trams.json")
	if roads["current_hours"] != 581.0 || roads["missing_hours"] != 139.0 {
		t.Fatal("unexpected April coverage")
	}
	gauges := verify("read_mobility_gauges", barcelona, "../examples/gauges/circle.json")
	if gauges["summary"].(object)["numeric"] != 45.0 {
		t.Fatal("unexpected gauge coverage")
	}
	flows := verify("read_mobility_flows", spain, "../examples/flows/full-pair.json")
	if flows["partial"] != false || flows["rows"].([]any)[0].(object)["expanded_trips"] != "1912.964" {
		t.Fatal("unexpected flow count")
	}
	cube := verify("read_idescat", catalonia, filepath.Join(audit, "idescat-coverage", "read.json"))
	if cube["total"] != 336.0 || cube["next_offset"] != 22.0 {
		t.Fatal("unexpected cube page")
	}
	plan := verify("plan_idescat_join", catalonia, filepath.Join(audit, "idescat-coverage", "plan.json"))
	if plan["combined"].(object)["pairs"] != 1710.0 {
		t.Fatal("unexpected territorial-time match count")
	}
	agg := verify("aggregate_table", tables, filepath.Join(audit, "qa030", "requests", "05-aggregate.json"))
	var csv object
	readPortalFixture(t, filepath.Join(audit, "qa030", "05-source-aggregate.json"), &csv)
	if agg["selected_rows"] != 2228016.0 || agg["groups_sha256"] != csv["groups_sha256"] {
		t.Fatal("Parquet aggregate differs from CSV")
	}
	// A restart without any modules must retain access to the same table.
	plain := openUniversal(t, bin, tables, nil)
	if !reflect.DeepEqual(agg, plain.call(t, "aggregate_table", agg["request"].(object))) {
		t.Fatal("detaching providers changed table results")
	}
	t.Run("rail", func(t *testing.T) {
		store := filepath.Join(audit, "gtfs-rail", "store")
		s := openUniversal(t, bin, store, []string{"spain"})
		var fixture object
		readPortalFixture(t, filepath.Join(audit, "gtfs-rail", "examples", "fgc.json"), &fixture)
		q := object{"capture_id": fixture["capture_id"], "schedule_id": fixture["schedule"].(object)["schedule_id"], "limit": 2}
		got := s.call(t, "match_gtfs_rt", q)
		if got["total"] != 958.0 || !reflect.DeepEqual(got, cli(t, legacy, store, q, "match_gtfs_rt")) {
			t.Fatal("GTFS-RT schedule match changed")
		}
	})
}

// Loading every provider must cover the existing offline operations without
// exposing an online tool or giving the MCP client a writable path.
func TestUniversalLockedDistribution(t *testing.T) {
	bin, store := universalBin(t), t.TempDir()
	names := []string{"barcelona", "catalonia", "spain", "discovery", "native", "evidence", "planner", "diagnostics", "spatial", "weather", "portals", "research", "explore", "analytics", "indicators", "transportnet", "sourcedir", "archives", "factors", "resources"}
	var args []string
	for _, name := range names {
		args = append(args, "-module", filepath.Join(bin, "modules", "civic-"+name))
	}
	run := func(args ...string) ([]byte, error) {
		return exec.CommandContext(t.Context(), filepath.Join(bin, "civic"), args...).Output()
	}
	bare, err := run("schemas")
	check(t, err)
	expected, err := os.ReadFile("../schemas/universal-v1.json")
	check(t, err)
	var want, got any
	check(t, json.Unmarshal(bare, &got))
	check(t, json.Unmarshal(expected, &want))
	if !reflect.DeepEqual(got, want) {
		t.Fatal("universal schema drift")
	}
	raw, err := run(append(args, "lock_modules")...)
	check(t, err)
	lock := filepath.Join(t.TempDir(), "providers.json")
	check(t, os.WriteFile(lock, raw, 0600))
	s := openUniversal(t, bin, store, names, "-module-lock", lock)
	tools, err := s.client.ListTools(t.Context(), nil)
	check(t, err)
	legacy, err := os.ReadFile("../schemas/v1.json")
	check(t, err)
	var catalog []struct{ Name string }
	check(t, json.Unmarshal(legacy, &catalog))
	set := map[string]bool{"list_modules": true, "read_table": true, "list_catalonia_municipalities": true, "get_observation_evidence": true, "get_spatial_evidence": true, "get_weather_evidence": true}
	for _, item := range catalog {
		set[item.Name] = true
	}
	for _, tool := range tools.Tools {
		if !set[tool.Name] {
			t.Fatalf("unregistered operation %s", tool.Name)
		}
		delete(set, tool.Name)
	}
	if len(set) > 0 {
		t.Fatal("missing offline operations", set)
	}
	s.call(t, "list_cities", object{})
	if _, err := run("-module-lock", lock, "-module", args[1], "schemas"); err == nil {
		t.Fatal("lock bypass")
	}
	var pinned struct{ Modules []struct{ SHA256 string } }
	check(t, json.Unmarshal(raw, &pinned))
	changed := bytes.Replace(raw, []byte(pinned.Modules[0].SHA256), []byte(strings.Repeat("0", 64)), 1)
	check(t, os.WriteFile(lock, changed, 0600))
	if out, err := run("-module-lock", lock, "schemas"); err == nil || len(out) > 0 {
		t.Fatal("accepted altered lock")
	}
}
