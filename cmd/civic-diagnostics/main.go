// Command civic-diagnostics serves the offline doctor tool.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/diagnostics"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionprovider"
)

func main() {
	regionprovider.Main("diagnostics", true, func(rt module.Runtime) ([]module.Tool, error) {
		return []module.Tool{diagnosticsprovider.Doctor(inventory.Universal(rt))}, nil
	})
}
