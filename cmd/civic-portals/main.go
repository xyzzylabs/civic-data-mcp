// Command civic-portals serves the offline portals provider.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/portals"
)

func main() { module.Main("portals", portalsprovider.Tools()...) }
