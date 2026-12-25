package packs

import "github.com/xyzzylabs/civic-data-mcp/internal/regions"

// Only the full distribution imports this package. The universal host and
// its providers never reach the compatibility catalog or its embedded files.
func init() {
	lib, err := Library("")
	if err != nil {
		panic(err)
	}
	if err := regions.Bind(lib); err != nil {
		panic(err)
	}
}
