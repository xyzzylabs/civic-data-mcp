// Command civic-discovery exposes local inventory and explicit release packs.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/directory"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/directory"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/search"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionprovider"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

func main() {
	regionprovider.WithLibrary("discovery", true, func(rt module.Runtime, lib []regions.Pack) ([]module.Tool, error) {
		d := directory.New(lib)
		return []module.Tool{searchprovider.SearchDatasets(inventory.Universal(rt)), directoryprovider.Cities(d), directoryprovider.Discover(d)}, nil
	})
}
