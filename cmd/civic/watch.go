package main

import (
	"errors"
	"flag"
	"io"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
)

// The operator owns the polling duration. MCP clients can request one sweep
// only. A stopped process leaves its completed observations available.
type watchResult struct {
	Polls    int            `json:"polls"`
	Saved    int            `json:"saved"`
	Failures int            `json:"failures"`
	Errors   map[string]int `json:"errors"`
	Last     rail.Batch     `json:"last"`
}

func watch(root string, args []string, in io.Reader) (watchResult, error) {
	f := flag.NewFlagSet("watch_gtfs", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	count := f.Int("count", 2, "finite sweep count")
	interval := f.Duration("interval", time.Minute, "minimum time between completed and new sweeps")
	if f.Parse(args) != nil || f.NArg() != 0 || *count < 1 || *count > 2880 || *interval < 30*time.Second || *interval > 24*time.Hour {
		return watchResult{}, errors.New("expected -count 1..2880 and -interval 30s..24h")
	}
	b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
	if err != nil || len(b) > service.MaxRequest {
		return watchResult{}, errors.New("expected a collection request")
	}
	tools, err := service.Configured("", true)
	if err != nil {
		return watchResult{}, err
	}
	for _, t := range tools {
		if t.Name != "capture_gtfs" {
			continue
		}
		out := watchResult{Errors: map[string]int{}}
		for i := 0; i < *count; i++ {
			if i > 0 {
				time.Sleep(*interval)
			}
			v, err := t.Run(root, b)
			if err != nil {
				return out, err
			}
			out.Last = v.(rail.Batch)
			out.Polls++
			out.Saved += len(out.Last.Entries)
			out.Failures += len(out.Last.Failures)
			for _, failure := range out.Last.Failures {
				out.Errors[failure.Source+"/"+failure.Kind+"/"+failure.Code]++
			}
		}
		return out, nil
	}
	return watchResult{}, errors.New("missing railway collector")
}
