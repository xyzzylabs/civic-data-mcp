// Command civic-flows stages a reviewed daily district matrix for offline reads.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/flows"
)

func main() {
	root := flag.String("store", "", "private local store")
	pins := flag.String("manifest", "", "reviewed MITMS source pins")
	dir := flag.String("dir", "", "directory with all four verified input files")
	prefix := flag.Bool("fetch-prefix", false, "download only the pinned prefix and its three references from MITMS")
	day := flag.Bool("fetch-day", false, "download one complete pinned MITMS daily file and its three references")
	flag.Parse()
	if *root == "" || *pins == "" || !oneMode(*dir, *prefix, *day) || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var v flows.Result
	var err error
	if *day {
		v, err = flows.FetchDay(ctx, *root, *pins)
	} else {
		v, err = flows.Import(ctx, *root, *pins, *dir)
	}
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(v)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func oneMode(dir string, prefix, day bool) bool {
	if dir != "" {
		return !prefix && !day
	}
	return prefix != day
}
