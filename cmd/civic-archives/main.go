// Command civic-archives exposes read-only archive discovery and metadata search.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/history"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/permission"
	"github.com/xyzzylabs/civic-data-mcp/internal/press"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcefinder"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcepack"
	"github.com/xyzzylabs/civic-data-mcp/internal/timeline"
)

func main() {
	tools := append(archives.Tools(), history.Tool(), history.NamesTool(), press.SearchTool(), timeline.Tool(), sourcefinder.Offline(), sourcefinder.LocalAlternatives(), sourcepack.Reader())
	tools = append(tools, permission.Tools()...)
	module.Main("archives", append(tools, archiveimage.Offline()...)...)
}
