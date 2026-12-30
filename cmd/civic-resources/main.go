// Command civic-resources supplies offline resource checks and annual joins.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

func main() { module.Main("resources", resources.Tools()...) }
