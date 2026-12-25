package integration_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A provider with a filtered full registry would pass the discovery checks.
// Test the actual executable dependency graph as well as its manifest.
func TestUniversalDomainContracts(t *testing.T) {
	const project = "github.com/xyzzylabs/civic-data-mcp/internal/"
	bin := universalBin(t)
	raw, err := os.ReadFile("../schemas/v1.json")
	check(t, err)
	var legacy []object
	check(t, json.Unmarshal(raw, &legacy))
	byName := map[string]object{}
	for _, v := range legacy {
		byName[v["name"].(string)] = v
	}
	moved := 0
	for _, domain := range []string{"spatial", "weather", "portals", "research", "discovery", "native", "planner", "diagnostics", "evidence"} {
		cmd := exec.CommandContext(t.Context(), "go", "list", "-deps", "../cmd/civic-"+domain)
		deps, err := cmd.Output()
		check(t, err)
		for _, dep := range strings.Fields(string(deps)) {
			pkg, local := strings.CutPrefix(dep, project)
			if !local {
				continue
			}
			switch pkg {
			case "acquire", "packs", "service", "stdio", "universal":
				t.Errorf("%s unexpectedly links %s", domain, pkg)
			case "spatial", "research", "weatherquery", "portalcatalog":
				if domain != "evidence" && map[string]string{"spatial": "spatial", "research": "research", "weatherquery": "weather", "portalcatalog": "portals"}[pkg] != domain {
					t.Errorf("%s links a different domain reader %s", domain, pkg)
				}
			}
			if strings.HasPrefix(pkg, "packs/") {
				t.Errorf("%s embeds %s", domain, pkg)
			}
			if domain == "discovery" && (pkg == "providers/search" || pkg == "providers/directory") {
				continue
			}
			if strings.HasPrefix(pkg, "providers/") && pkg != "providers/"+domain {
				t.Errorf("%s links %s", domain, pkg)
			}
		}
		path := filepath.Join(bin, "modules", "civic-"+domain)
		data, err := exec.CommandContext(t.Context(), path, "schemas").Output()
		check(t, err)
		var manifest struct {
			Name  string
			Tools []object
		}
		check(t, json.Unmarshal(data, &manifest))
		if manifest.Name != domain || len(manifest.Tools) != len(providerTools[domain]) {
			t.Fatalf("unexpected %s manifest", domain)
		}
		for _, tool := range manifest.Tools {
			name := tool["name"].(string)
			if !slices.Contains(providerTools[domain], name) {
				t.Fatalf("%s exposed %s", domain, name)
			}
			if name == "get_weather_evidence" || name == "get_spatial_evidence" {
				continue
			}
			if !reflect.DeepEqual(tool, byName[name]) {
				t.Errorf("%s changed the published contract for %s", domain, name)
			}
			moved++
		}
	}
	if moved != 29 {
		t.Fatalf("expected 29 preserved operations, got %d", moved)
	}
}

// The selected operators mount different roots. The evidence readers must
// reject other namespaces and the private research mapping must stay hidden.
func TestUniversalDomainIsolation(t *testing.T) {
	bin := universalBin(t)
	modules := []string{"spatial", "weather", "portals", "research"}
	var flags []string
	for _, name := range modules {
		flags = append(flags, "-module-store", name+"="+t.TempDir())
	}
	s := openUniversal(t, bin, t.TempDir(), modules, flags...)
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name string
		args object
	}{
		{"get_weather_evidence", object{"evidence_id": "geo1.abc." + id}},
		{"get_spatial_evidence", object{"evidence_id": "wx1." + id + ".0.1." + id}},
		{"get_evidence", object{"evidence_id": "wx1." + id + ".0.1." + id}},
		{"read_research_panel", object{"dataset_sha256": id, "table": "private", "month": "2024-04"}},
		{"read_catalog_matrix", object{"matrix_id": id, "mode": "invalid"}},
		{"get_geojson", object{"snapshot_id": id, "lat": 41.4}},
		{"get_weather_coverage", object{"snapshot_id": id, "grain": "hour", "start": "2024-04-01T00:00:00+02:00", "end": "2024-04-01T01:00:00+02:00", "timezone": "Europe/Madrid", "store": "other"}},
	} {
		res, err := s.client.CallTool(t.Context(), &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err == nil && !res.IsError {
			t.Fatalf("invalid call accepted for %s", tc.name)
		}
	}
	s.call(t, "list_modules", object{})
}

// This fixture is an isolated development export prepared from the five
// pinned public inputs for April 2024. No experiment packages are required.
func TestUniversalDomainPanel(t *testing.T) {
	root := os.Getenv("CIVIC_DOMAIN_APRIL")
	if root == "" {
		t.Skip("set CIVIC_DOMAIN_APRIL to the single-month development directory")
	}
	var receipt object
	readPortalFixture(t, filepath.Join(root, "dataset.json"), &receipt)
	store := filepath.Join(root, "research-store")
	s := openUniversal(t, universalBin(t), t.TempDir(), []string{"research"}, "-module-store", "research="+store)
	id := receipt["dataset_sha256"]
	got := s.call(t, "get_research_coverage", object{"dataset_sha256": id})
	if !reflect.DeepEqual(got, receipt) || got["hours"] != 720.0 || got["cell_hours"] != 1350000.0 {
		t.Fatal("unexpected April coverage")
	}
	for _, kind := range []string{"panel", "sensors", "links"} {
		q := object{"dataset_sha256": id, "month": "2024-04", "table": kind, "limit": 2}
		got := s.call(t, "read_research_panel", q)
		if !reflect.DeepEqual(got, cli(t, binaries(t), store, q, "read_research_panel")) || got["next_offset"] != 2.0 {
			t.Fatalf("unexpected %s page", kind)
		}
	}
}
