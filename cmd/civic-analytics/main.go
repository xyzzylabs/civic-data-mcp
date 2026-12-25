// Command civic-analytics serves verified table statistics without network access.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/analytics"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func main() { module.Main("analytics", analytics.Tools()...) }
