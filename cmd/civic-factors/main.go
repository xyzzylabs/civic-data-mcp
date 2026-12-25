// Command civic-factors serves exploratory associations between pinned series.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/factors"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func main() { module.Main("factors", factors.Tools()...) }
