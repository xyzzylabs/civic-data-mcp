// Command civic-spatial serves the offline spatial provider.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/spatial"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionprovider"
)

func main() {
	regionprovider.Main("spatial", false, func(module.Runtime) ([]module.Tool, error) { return spatialprovider.Tools(), nil })
}
