package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func expansionCommand(store string, online bool, args []string, in io.Reader) (any, error) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	matrix := flags.String("matrix-store", "", "verified matrix store")
	out := flags.String("out", "", "private destination")
	samples := flags.String("samples", "", "optional prior civic-expand directory")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || *matrix == "" {
		return nil, errors.New("expected -matrix-store DIR")
	}
	b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
	if err != nil || len(b) > service.MaxRequest || !tabular.UniqueJSON(b) {
		return nil, errors.New("expected a single small JSON object with unique fields")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if args[0] == "replay_catalog_expansion" {
		var req struct {
			ID string `json:"expansion_id"`
		}
		if online || *out != "" || *samples != "" || d.Decode(&req) != nil {
			return nil, errors.New("replay requires an offline expansion_id and matrix store only")
		}
		return portalcatalog.ReplayExpansion(ctx, store, *matrix, req.ID)
	}
	q := portalcatalog.ExpansionRequest{MaxPages: 3, PageSize: 500}
	if *out == "" || d.Decode(&q) != nil {
		return nil, errors.New("expected -out STORE and expansion parameters")
	}
	return portalcatalog.ExpandCatalog(ctx, store, *matrix, *out, *samples, q, online)
}
