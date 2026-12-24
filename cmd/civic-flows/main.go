// Command civic-flows stages a reviewed daily district matrix for offline reads.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/xyzzylabs/civic-data-mcp/internal/flows"
)

func main() {
	root := flag.String("store", "", "private local store")
	pins := flag.String("manifest", "", "reviewed MITMS source pins")
	dir := flag.String("dir", "", "directory with all four verified input files")
	fetch := flag.Bool("fetch-prefix", false, "download only the pinned prefix and its three references from MITMS")
	flag.Parse()
	if *root == "" || *pins == "" || (*dir != "") == *fetch || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	v, err := flows.Import(ctx, *root, *pins, *dir)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(v)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
