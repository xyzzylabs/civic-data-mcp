// Command civic-expand acquires bounded, projected pages from a verified
// catalogue cohort or analyzes an entire saved cohort offline.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type observation struct {
	CatalogID string          `json:"catalog_id"`
	CaptureID string          `json:"capture_id"`
	Request   portals.Request `json:"request"`
	CheckedAt string          `json:"checked_at,omitempty"`
	SampleID  string          `json:"sample_id,omitempty"`
	Source    *portals.Source `json:"source,omitempty"`
	Rows      int             `json:"rows"`
	More      bool            `json:"more"`
	Error     string          `json:"error,omitempty"`
}

func projection(e portalcatalog.Entry, limit int) portals.Request {
	// Leave room for the look-ahead row in large polygon responses.
	if e.Portal == "generalitat" {
		switch e.DatasetID {
		case "iqpi-zasj":
			limit = min(limit, 100)
		case "ne55-4fc5":
			limit = min(limit, 5)
		}
	}
	review := portaljoin.ReviewFields(e.Portal, e.DatasetID, e.Profile.Time.Selected.Fields)
	columns := append(slices.Clone(e.Profile.Space.Selected.Fields), review.TimeFields...)
	return portals.Request{Portal: e.Portal, DatasetID: e.DatasetID, ResourceID: e.ResourceID, Limit: limit, Columns: columns}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	capture := flag.String("capture-id", "", "expand one verified catalogue capture using a projected JSON request on stdin")
	from := flag.String("from", "", "frozen audit containing receipt.json, store and input")
	store := flag.String("store", "", "local sample store")
	online := flag.Bool("online", false, "acquire one projected page per dataset")
	only := flag.String("dataset", "", "restrict acquisition to one dataset ID")
	limit := flag.Int("limit", 500, "maximum rows per page (1..500)")
	var analysis analysisOptions
	analysis.flags(flag.CommandLine)
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	single, err := singlePageMode(flag.CommandLine)
	if err != nil {
		return err
	}
	if single {
		return expandOne(ctx, *store, *capture, *online, os.Stdin, os.Stdout)
	}
	if *from == "" || *store == "" || flag.NArg() != 0 || *limit < 1 || *limit > 500 {
		return fmt.Errorf("provide -from, -store and a valid page limit")
	}
	if err := analysis.validate(flag.CommandLine); err != nil {
		return err
	}
	var receipt portalcatalog.Receipt
	b, err := os.ReadFile(filepath.Join(*from, "receipt.json"))
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &receipt); err != nil {
		return err
	}
	entries, err := portalcatalog.Cohort(filepath.Join(*from, "store"), receipt.CatalogID)
	if err != nil {
		return err
	}
	if analysis.journal != "" {
		return analysis.run(ctx, *store, receipt.CatalogID, entries, os.Stdout)
	}
	input := filepath.Join(*from, "input")
	seeds, err := portals.LoadSeeds(input, input)
	if err != nil {
		return err
	}
	byID := map[string]portals.Seed{}
	for _, s := range seeds {
		byID[s.Portal+"/"+s.DatasetID] = s
	}
	work := map[string][]observation{}
	enc := json.NewEncoder(os.Stdout)
	for _, e := range entries {
		if *only != "" && e.DatasetID != *only {
			continue
		}
		o := observation{CatalogID: receipt.CatalogID, CaptureID: e.CaptureID, Request: projection(e, *limit)}
		s, ok := byID[e.Portal+"/"+e.DatasetID]
		if !ok || s.Route != e.Route || !slices.ContainsFunc(s.Options, func(q portals.Request) bool { return q.ResourceID == e.ResourceID }) {
			return fmt.Errorf("input mismatch for %s", e.DatasetID)
		}
		work[e.Portal] = append(work[e.Portal], o)
		if !*online {
			if err := enc.Encode(o); err != nil {
				return err
			}
		}
	}
	if len(work) == 0 {
		return fmt.Errorf("no matching datasets")
	}
	if !*online {
		return nil
	}

	results := make(chan observation)
	var wg sync.WaitGroup
	for portal, batch := range work {
		wg.Go(func() {
			engine := new(portals.Engine)
			delay := 500 * time.Millisecond
			if portal == "barcelona" {
				delay = 2200 * time.Millisecond
			}
			for i, o := range batch {
				if i > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(delay):
					}
				}
				q := o.Request
				s := byID[portal+"/"+q.DatasetID]
				o.CheckedAt = time.Now().UTC().Format(time.RFC3339)
				p, raw, err := engine.Expand(ctx, s, q)
				if err == nil {
					o.Source = &p.Sources[1]
					o.Rows = len(p.Rows)
					o.More = p.More
					o.SampleID, err = portals.SaveSample(ctx, *store, s, p, raw)
				}
				if err != nil {
					o.Error = err.Error()
				}
				select {
				case results <- o:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() { wg.Wait(); close(results) }()
	failures := 0
	for o := range results {
		if err := enc.Encode(o); err != nil {
			return err
		}
		if o.Error != "" {
			failures++
		}
	}
	if failures != 0 {
		return fmt.Errorf("%d acquisitions failed, inspect the journal", failures)
	}
	return ctx.Err()
}
