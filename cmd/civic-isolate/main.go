// Command civic-isolate creates a measurement-only view for an offline reader.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
	"os"
)

func main() {
	store := flag.String("store", "", "private research store")
	id := flag.String("dataset-sha256", "", "pinned research dataset ID")
	key := flag.String("key", "", "independent private 32-byte run key")
	from := flag.Int("from", -1, "first elapsed hour ordinal, inclusive")
	count := flag.Int("hours", 0, "number of hours to expose")
	out := flag.String("out", "", "new operator output directory")
	flag.Parse()
	if *store == "" || *id == "" || *key == "" || *out == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	r, e := research.Isolate(context.Background(), *store, *id, *key, *out, *from, *count)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	if json.NewEncoder(os.Stdout).Encode(r) != nil {
		os.Exit(1)
	}
}
