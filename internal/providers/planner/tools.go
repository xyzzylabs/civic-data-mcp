// Package plannerprovider shares the plan_query tool contract across distributions.
package plannerprovider

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/planner"
)

func PlanQuery(cfg *inventory.Configuration) module.Tool {
	return contracts.Contextual("plan_query", "Check a question against installed snapshots, spatial references, dates and supported joins. Returns arguments for join_sources, get_geojson, query_data, get_weather_coverage or a mobility reader, or explicit blockers.", func(ctx context.Context, root string, q planner.PlanRequest) (planner.PlanResult, error) {
		return planner.Plan(ctx, cfg, root, q)
	}, func(_ string, in *jsonschema.Schema) {
		ids := in.Properties["snapshot_ids"]
		n := 14
		ids.MaxItems, ids.UniqueItems = &n, true
		ids.Items.Pattern = "^[0-9a-f]{64}$"
		in.Properties["datasets"].MaxItems = &n
		for field, b := range map[string][2]float64{"lat": {-90, 90}, "lon": {-180, 180}, "radius_m": {1, 10000}} {
			p := in.Properties[field]
			p.Minimum, p.Maximum = &b[0], &b[1]
		}
	})
}
