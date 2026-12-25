// Command civic-transportnet serves local, scheduled transit queries.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/transportnet"
)

func main() { module.Main("transportnet", transportnet.Tools()...) }
