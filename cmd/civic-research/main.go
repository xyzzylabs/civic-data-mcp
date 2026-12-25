// Command civic-research serves the offline research provider.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/research"
)

func main() { module.Main("research", researchprovider.Tools()...) }
