// Command civic-data-mcp offers offline stdio queries and optional source acquisition.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/service"
	"github.com/xyzzylabs/civic-data-mcp/internal/stdio"
)

func main() {
	root := flag.String("store", "", "private local store")
	measurements := flag.String("context-store", "", "optional read-only measurement store for join_gtfs_context")
	pack := flag.String("pack", "", "operator source pack")
	version := flag.Bool("version", false, "print build identity and exit")
	profile := flag.String("profile", "all", "all, core, geo, transport or research")
	online := flag.Bool("online", false, "allow public catalogue search and local installation")
	flag.Parse()
	if *version {
		if json.NewEncoder(os.Stdout).Encode(service.BuildInfo(true)) != nil {
			os.Exit(1)
		}
		return
	}
	tools, err := service.Profile(*pack, *online, *measurements, *profile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *root == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: civic-data-mcp -store DIR [-context-store DIR] [-pack FILE] [-online] [-profile NAME]")
		os.Exit(2)
	}
	if err := stdio.Serve(context.Background(), *root, tools); err != nil {
		fmt.Fprintln(os.Stderr, "stdio server stopped with an error")
		os.Exit(1)
	}
}
