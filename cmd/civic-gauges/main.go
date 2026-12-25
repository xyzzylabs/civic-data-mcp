// Command civic-gauges prepares a private pair of annual Barcelona gauge
// snapshots and emits a verified first page with a reusable offline request.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/gauges"
)

func main() {
	root := flag.String("store", "", "parent directory of the private gauges store")
	dir := flag.String("dir", "", "directory with both annual municipal CSVs")
	manifest := flag.String("manifest", "", "operator JSON input pins")
	month := flag.String("month", "", "profile month YYYY-MM")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	page, err := gauges.Import(context.Background(), *root, *manifest, *dir, *month)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(page)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
