// Command civic-sourcedir discovers API candidates in local metadata.
package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

func main() { module.Main("sourcedir", sourcedir.Tools()...) }
