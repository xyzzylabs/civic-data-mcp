// Command civic-evidence serves the offline evidence provider.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/evidence"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionprovider"
)

func main() {
	regionprovider.Main("evidence", false, func(module.Runtime) ([]module.Tool, error) { return evidenceprovider.Tools(), nil })
}
