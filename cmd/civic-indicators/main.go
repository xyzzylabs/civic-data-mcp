// Command civic-indicators resolves selected regional releases and operator table mappings.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/indicators"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionprovider"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

func main() {
	regionprovider.WithLibrary("indicators", false, func(_ module.Runtime, lib []regions.Pack) ([]module.Tool, error) {
		return indicators.Tools(lib), nil
	})
}
