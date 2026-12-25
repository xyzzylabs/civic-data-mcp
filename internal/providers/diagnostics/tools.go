// Package diagnosticsprovider shares the doctor tool contract across distributions.
package diagnosticsprovider

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/diagnostics"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func Doctor(cfg *inventory.Configuration) module.Tool {
	return contracts.Contextual("doctor", "Inspect the configured local snapshot store, missing dependencies and readiness. Optional verify rechecks one bounded page of source bytes. Never downloads data.", func(ctx context.Context, root string, q diagnostics.DoctorRequest) (diagnostics.Report, error) {
		return diagnostics.Inspect(ctx, cfg, root, q)
	}, func(_ string, in *jsonschema.Schema) {
		in.Properties["namespace"].Enum = []any{"root", "flows", "traffic", "gauges"}
		zero := 0.0
		in.Properties["offset"].Minimum = &zero
		in.Properties["road_clock"].Enum = []any{"Europe/Madrid"}
	})
}
