// Package searchprovider shares the search_datasets tool contract across distributions.
package searchprovider

import (
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func SearchDatasets(cfg *inventory.Configuration) module.Tool {
	return contracts.Contextual("search_datasets", "Find native, pack and mobility editions in English, Spanish, Catalan or Russian. Use the returned access tool and arguments for nested snapshots.", cfg.Search, func(_ string, in *jsonschema.Schema) {
		in.Properties["road_clock"].Enum = []any{"Europe/Madrid"}
	})
}
