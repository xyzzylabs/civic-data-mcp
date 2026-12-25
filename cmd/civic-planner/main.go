// Command civic-planner serves the offline plan_query tool.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/planner"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionprovider"
)

func main() {
	regionprovider.Main("planner", true, func(rt module.Runtime) ([]module.Tool, error) {
		return []module.Tool{plannerprovider.PlanQuery(inventory.Universal(rt))}, nil
	})
}
