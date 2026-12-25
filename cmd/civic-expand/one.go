package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func singlePageMode(fs *flag.FlagSet) (bool, error) {
	single := false
	valid := fs.NArg() == 0
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "capture-id":
			single = true
		case "store", "online":
		default:
			valid = false
		}
	})
	if single && !valid {
		return false, fmt.Errorf("single-page mode takes only -store, -capture-id and optional -online")
	}
	return single, nil
}

func expandOne(ctx context.Context, store, id string, online bool, in io.Reader, out io.Writer) error {
	if store == "" || id == "" {
		return fmt.Errorf("provide -store and -capture-id")
	}
	const maxInput = 16 << 10
	b, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	var page portals.ExpansionPage
	if err != nil || len(b) > maxInput || !validPageJSON(b) || json.Unmarshal(b, &page) != nil {
		return fmt.Errorf("expected one JSON object with columns, limit and optional offset and string filters")
	}
	o, err := new(portals.Engine).ExpandOne(ctx, store, id, page, online)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(o)
}

// encoding/json normally accepts null as an empty string in a string map.
// Exact filters must distinguish those requests before constructing a URL.
func validPageJSON(b []byte) bool {
	var fields map[string]any
	if !tabular.UniqueJSON(b) || json.Unmarshal(b, &fields) != nil || fields["columns"] == nil || fields["limit"] == nil {
		return false
	}
	for name, value := range fields {
		switch name {
		case "columns", "limit", "offset":
			if value == nil {
				return false
			}
		case "filters":
			m, ok := value.(map[string]any)
			if !ok {
				return false
			}
			for _, v := range m {
				if _, ok := v.(string); !ok {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}
