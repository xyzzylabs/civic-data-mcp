// Command civic-weather serves the offline weather provider.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/weather"
)

func main() { module.Main("weather", weatherprovider.Tools()...) }
