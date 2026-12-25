// Package directoryprovider describes only operator-selected city packs.
package directoryprovider

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/directory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func Cities(d directory.Directory) module.Tool {
	return contracts.Tool("list_cities", "List configured cities, their municipality codes and how many reviewed releases are installed.", d.Cities)
}
func Discover(d directory.Directory) module.Tool {
	return contracts.Tool("discover_sources", "List reviewed source keys, digests and installed editions for a city. Reads local manifests only.", d.Discover)
}
