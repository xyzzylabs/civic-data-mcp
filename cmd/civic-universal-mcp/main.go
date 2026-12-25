// Command civic-universal-mcp runs an offline MCP server with optional external providers.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/stdio"
	"github.com/xyzzylabs/civic-data-mcp/internal/universal"
	"github.com/xyzzylabs/civic-data-mcp/internal/version"
)

const usage = "civic-data-mcp -store DIR [-module /absolute/provider [-pack /absolute/pack] | -module-lock FILE] [-module-store NAME=/absolute/store]"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "-help") {
		fmt.Println(usage)
		return
	}
	c, args, err := universal.Parse(os.Args[1:])
	if err != nil || len(args) != 0 || (!c.Version && c.Store == "") {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if c.Version {
		if json.NewEncoder(os.Stdout).Encode(version.BuildInfo(true, "")) != nil {
			os.Exit(1)
		}
		return
	}
	ctx := context.Background()
	tools, err := c.Tools(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := stdio.Serve(ctx, c.Store, tools); err != nil {
		fmt.Fprintln(os.Stderr, "stdio server stopped with an error")
		os.Exit(1)
	}
}
