package inventory

import (
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func TestRestrictAccess(t *testing.T) {
	rt := module.Runtime{Tools: []string{"read_traffic"}, SchemaSHA256: "schema", RegistrySHA256: "registry"}
	cfg := Universal(rt)
	rt.Tools[0] = "read_mobility_flows"
	if cfg.Profile != UniversalProfile || cfg.SchemaSHA256 != "schema" || cfg.RegistrySHA256 != "registry" || cfg.Online {
		t.Fatalf("unexpected store capabilities: %+v", cfg)
	}
	a := catalog.Access{Tool: "read_traffic", Arguments: map[string]any{"limit": 1}, Requires: []string{"road_clock"}}
	cfg.RestrictAccess(&a, "transport")
	if a.Tool != "read_traffic" || a.Arguments == nil || !slices.Equal(a.Requires, []string{"road_clock"}) {
		t.Fatal("enabled reader changed")
	}
	a.Tool = "read_mobility_flows"
	cfg.RestrictAccess(&a, "transport")
	if a.Tool != "" || a.Arguments != nil || !slices.Equal(a.Requires, []string{"road_clock", "tool:read_mobility_flows"}) {
		t.Fatalf("unavailable reader exposed: %+v", a)
	}
	a = catalog.Access{Tool: "read_traffic", Arguments: map[string]any{"limit": 1}}
	profile := Configuration{Profile: "core"}
	profile.RestrictAccess(&a, "transport")
	if a.Tool == "" || a.Arguments == nil || !slices.Equal(a.Requires, []string{"profile:transport"}) {
		t.Fatal("legacy profile changed")
	}
}
