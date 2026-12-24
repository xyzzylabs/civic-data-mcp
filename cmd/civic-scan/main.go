// Command civic-scan runs a rate-limited operator census. It is never exposed over MCP.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	input := flag.String("input", "", "private directory containing the catalogue extracts and receipts")
	store := flag.String("store", "", "private portal store")
	online := flag.Bool("online", false, "allow public row queries")
	only := flag.String("portal", "", "restrict the sweep to one portal")
	resume := flag.String("resume", "", "previous NDJSON attempts, skip completed requests and retry temporary failures")
	retry := flag.String("retry", "", "with -resume: smaller, alternate, recheck, or project")
	columns := flag.String("columns", "", "comma-separated projection for a single -retry project dataset")
	index := flag.Bool("index", false, "verify -resume attempts and install a complete local catalog offline")
	flag.Parse()
	if *input == "" || *store == "" || flag.NArg() != 0 {
		return fmt.Errorf("-input and -store are required")
	}
	seeds, err := portals.LoadSeeds(*input, *input)
	if err != nil {
		return err
	}
	if *index && (*online || *retry != "") ||
		(*retry != "" || *index) && *resume == "" ||
		!slices.Contains([]string{"", "smaller", "alternate", "recheck", "project"}, *retry) ||
		*columns != "" && *retry != "project" {
		return fmt.Errorf("invalid retry, resume or index options")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	var journal map[string][]portals.Attempt
	if *resume != "" {
		f, err := os.Open(*resume)
		if err != nil {
			return err
		}
		defer f.Close()
		journal, err = portalcatalog.ReadAttempts(f, seeds)
		if err != nil {
			return err
		}
	}
	var batch []portals.Seed
	for _, s := range seeds {
		if *only != "" && *only != s.Portal {
			continue
		}
		if *index {
			batch = append(batch, s)
			continue
		}
		probe, ok := selectProbe(s, journal[s.Portal+"/"+s.DatasetID], *retry, *columns)
		if ok {
			batch = append(batch, probe)
		}
	}
	if *index {
		filtered := map[string][]portals.Attempt{}
		for _, s := range batch {
			key := s.Portal + "/" + s.DatasetID
			if len(journal[key]) > 0 {
				filtered[key] = journal[key]
			}
		}
		idx, err := portalcatalog.Build(ctx, *store, batch, filtered)
		if err != nil {
			return err
		}
		receipt, err := portalcatalog.Install(*store, idx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(receipt)
	}
	if *columns != "" && len(batch) != 1 {
		return fmt.Errorf("custom projection requires one dataset")
	}
	if len(batch) == 0 {
		return fmt.Errorf("no eligible datasets")
	}
	if !*online {
		return json.NewEncoder(os.Stdout).Encode(batch)
	}
	return sweep(ctx, batch, *store, func(a portals.Attempt) error { return json.NewEncoder(os.Stdout).Encode(a) })
}

// selectProbe never reuses a URL from a journal. Rebuild requests from
// the checked census and keep successful samples immutable across retries.
func selectProbe(s portals.Seed, history []portals.Attempt, retry, columns string) (portals.Seed, bool) {
	if len(history) == 0 {
		return s, retry == ""
	}
	seen := map[string]bool{}
	for _, a := range history {
		if a.Code == "sampled" {
			return s, false
		}
		seen[a.Request.ResourceID] = true
	}
	a := history[len(history)-1]
	if retry == "alternate" {
		for _, q := range s.Options {
			if !seen[q.ResourceID] {
				s.Options = []portals.Request{q}
				return s, true
			}
		}
		return s, false
	}
	q := a.Request
	if retry == "" {
		s.Options = []portals.Request{q}
		return s, a.Code == "rate_limited" || a.Code == "fetch_timeout" || a.Code == "fetch_failed" && a.Detail != "publisher response: Found" && a.Detail != "publisher response: Moved Permanently"
	}
	if a.Code == "empty" {
		return s, false
	}

	if retry == "smaller" || retry == "project" {
		if a.Code != "budget_exceeded" || retry == "smaller" && a.Request.Limit == 1 {
			return s, false
		}
		q.Limit = 1
		if retry == "project" {
			q.Columns = nil
			if columns != "" {
				q.Columns = strings.Split(columns, ",")
			} else {
				schema, err := s.Schema()
				if err != nil {
					return s, false
				}
				for _, f := range schema.Datasets[0].Fields {
					switch strings.ToLower(f.Type) {
					case "number", "text", "calendar date", "date", "timestamp", "checkbox", "money":
						q.Columns = append(q.Columns, f.Name)
					}
					if len(q.Columns) == 12 {
						break
					}
				}
			}
			if len(q.Columns) == 0 || len(q.Columns) > 12 || slices.Equal(q.Columns, a.Request.Columns) {
				return s, false
			}
		}
	}
	s.Options = []portals.Request{q}
	return s, true
}

type pace struct {
	sync.Mutex
	next  time.Time
	delay time.Duration
}

func (p *pace) wait(ctx context.Context) error {
	p.Lock()
	defer p.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(p.next)):
	}
	p.next = time.Now().Add(p.delay)
	return nil
}
func (p *pace) cooldown() { p.Lock(); defer p.Unlock(); p.next = time.Now().Add(20 * time.Second) }

func sweep(ctx context.Context, seeds []portals.Seed, store string, emit func(portals.Attempt) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	work := map[string]chan portals.Seed{}
	results := make(chan portals.Attempt)
	for _, s := range seeds {
		if _, ok := work[s.Portal]; !ok {
			ch := make(chan portals.Seed, len(seeds))
			work[s.Portal] = ch
			n := 2
			rate := &pace{delay: 350 * time.Millisecond}
			if s.Portal == "barcelona" {
				n = 1
				rate.delay = 2150 * time.Millisecond
			}
			if s.Portal == "reus" {
				n = 1
				rate.delay = 5100 * time.Millisecond
			}
			if s.Portal == "girona" || s.Portal == "diba" {
				n = 1
			}
			e := new(portals.Engine)
			for i := 0; i < n; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for seed := range ch {
						if ctx.Err() != nil {
							return
						}
						child, stop := context.WithTimeout(ctx, 60*time.Second)
						a := e.Probe(child, store, seed, seed.Options[0], rate.wait)
						stop()
						if a.Code == "rate_limited" || a.Detail == "publisher response: Service Unavailable" {
							rate.cooldown()
						}
						if ctx.Err() == nil {
							results <- a
						}
					}
				}()
			}
		}
		work[s.Portal] <- s
	}
	for _, ch := range work {
		close(ch)
	}
	go func() { wg.Wait(); close(results) }()
	var failure error
	for a := range results {
		if failure == nil {
			failure = emit(a)
			if failure != nil || a.Code == "store_error" {
				if failure == nil {
					failure = fmt.Errorf("private store write failed")
				}
				cancel()
			}
		}
	}
	if failure != nil {
		return failure
	}
	return ctx.Err()
}
