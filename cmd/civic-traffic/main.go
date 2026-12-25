// Command civic-traffic imports a pinned local Barcelona traffic CSV, its
// dictionary and, for TRAMS, road geometry. It emits a read_traffic request.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/traffic"
)

func run(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("civic-traffic", flag.ContinueOnError)
	store := f.String("store", "", "parent of the private traffic store")
	pins := f.String("manifest", "", "trusted JSON document with access_date and inputs")
	path := f.String("archive", "", "registered monthly CSV alongside metadata and road reference")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *store == "" || *pins == "" || *path == "" {
		return fmt.Errorf("expected -store, -manifest and -archive")
	}
	q, err := traffic.Import(ctx, *store, *pins, filepath.Dir(*path), filepath.Base(*path))
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(q)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
