// Command civic-explore combines explicitly selected packs and offline stores.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/explore"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionprovider"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

func main() {
	regionprovider.WithLibrary("explore", true, func(rt module.Runtime, lib []regions.Pack) ([]module.Tool, error) {
		return explore.Tools(lib, inventory.Universal(rt), nil), nil
	})
}
