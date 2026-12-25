// Command civic-native serves the offline native provider.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/native"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionprovider"
)

func main() {
	regionprovider.Main("native", false, func(module.Runtime) ([]module.Tool, error) { return nativeprovider.Tools(), nil })
}
