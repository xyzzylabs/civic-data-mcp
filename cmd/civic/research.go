package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"

	"github.com/xyzzylabs/civic-data-mcp/internal/research"
)

func researchCommand(store string, args []string) (any, error) {
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(io.Discard)
	inputs := f.String("inputs", "", "private source directory")
	manifest := f.String("manifest", "", "pinned monthly plan")
	workers := f.Int("workers", 1, "1..4 concurrent months")
	key := f.String("key", "", "private random 32-byte key file")
	indexID := f.String("index", "", "verified research index ID")
	if err := f.Parse(args[1:]); err != nil || f.NArg() != 0 || *inputs == "" || (*manifest == "") == (*indexID == "") || *workers < 1 || *workers > 4 {
		return nil, errors.New("expected -inputs DIR -manifest FILE [-workers N]")
	}
	ctx := context.Background()
	if args[0] == "index_research" {
		if *key != "" || *indexID != "" {
			return nil, errors.New("index_research requires a manifest and no key")
		}
		return research.Index(ctx, store, *inputs, *manifest, *workers, os.Stderr)
	}
	if *key == "" {
		return nil, errors.New("prepare_research requires -key FILE")
	}
	if *indexID == "" {
		idx, err := research.Index(ctx, store, *inputs, *manifest, *workers, os.Stderr)
		if err != nil {
			return nil, err
		}
		*indexID = idx.ID
	}
	return research.Prepare(ctx, store, *inputs, *indexID, *key, research.PanelVersion, *workers, os.Stderr)
}
