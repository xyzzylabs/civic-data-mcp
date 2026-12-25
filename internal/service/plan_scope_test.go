package service

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/diagnostics"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/planner"
)

func TestPlanReaderScope(t *testing.T) {
	root := t.TempDir()
	id := prepareRoad(t, root)
	query := []byte(`{"question":"estado del tráfico en abril de 2024","language":"es","road_clock":"Europe/Madrid"}`)
	plan := func(cfg *inventory.Configuration) PlanResult {
		t.Helper()
		result, err := plannerprovider.PlanQuery(cfg).Run(root, query)
		if err != nil {
			t.Fatal(err)
		}
		return result.(PlanResult)
	}
	for _, test := range []struct {
		cfg  *inventory.Configuration
		code string
	}{
		{inventory.Universal(module.Runtime{Tools: []string{"plan_query", "read_traffic"}}), "tool_required"},
		{&inventory.Configuration{Profile: "core"}, "profile_required"},
	} {
		got := plan(test.cfg)
		if got.Status != "blocked" || got.Tool != "" || got.Arguments != nil || got.MobilityArguments != nil || len(got.Issues) != 1 || got.Issues[0].Code != test.code {
			t.Fatalf("disabled target was actionable: %+v", got)
		}
	}
	got := plan(inventory.Universal(module.Runtime{Tools: []string{"join_sources"}}))
	if got.Status != "ready" || got.Tool != "join_sources" || got.Arguments == nil || !slices.Equal(got.Arguments.IDs, []string{id}) {
		t.Fatalf("enabled target was blocked: %+v", got)
	}
}

func TestDoctorStoreScope(t *testing.T) {
	root := t.TempDir()
	id := prepareRoad(t, root)
	doctor := diagnosticsprovider.Doctor(inventory.Universal(module.Runtime{Tools: []string{"doctor"}}))
	check := func() Check {
		t.Helper()
		v, err := doctor.Run(root, []byte(`{"verify":true}`))
		if err != nil {
			t.Fatal(err)
		}
		report := v.(Report)
		if report.Status != "attention" || len(report.Checks) != 1 {
			t.Fatal(report)
		}
		return report.Checks[0]
	}
	got := check()
	if got.Status != "blocked" || got.Access.Tool != "" || got.Access.Arguments != nil || !slices.Contains(got.Access.Requires, "tool:describe_dataset") {
		t.Fatalf("missing reader: %+v", got)
	}
	path := filepath.Join(root, id, "source.csv")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-2] ^= 1
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got = check(); got.Status != "invalid" || got.Error != "digest_mismatch" {
		t.Fatalf("reader masking skipped verification: %+v", got)
	}
}
