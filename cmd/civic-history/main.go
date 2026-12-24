// Command civic-history captures stratified pages from incomplete expanded samples.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type observation struct {
	Base    string              `json:"base_sample_id"`
	Portal  string              `json:"portal"`
	Dataset string              `json:"dataset_id"`
	Page    portals.HistoryPage `json:"page"`
	Error   string              `json:"error,omitempty"`
}
type job struct {
	id   string
	base portals.Result
}

func queries(p portals.Result, total int) []portals.HistoryQuery {
	var out []portals.HistoryQuery
	add := func(order string, offset, n int) {
		h := portals.HistoryQuery{Order: order, Offset: offset, Limit: n, PublisherPoint: p.Request.DatasetID == "tasf-thgu"}
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	if p.Request.DatasetID == "ne55-4fc5" {
		for i := 0; i < min(total, 16); i++ {
			add("source", i, 1)
		}
		return out
	}
	if p.Mode == "diba_cido" {
		// CIDO requires offsets to fall on page boundaries.
		for _, part := range []int{0, 1, 2, 3, 4} {
			add("source", ((total-1)*part/4/500)*500, 500)
		}
		return out
	}
	n := min(500, p.Request.Limit)
	if p.Request.DatasetID == "iqpi-zasj" {
		n = 20
	}
	if total <= 3*n {
		for i := 0; i < total; i += n {
			add("source", i, n)
		}
		return out
	}
	add("source", 0, n)
	step := min(200, n)
	add("early", 0, step)
	add("late", 0, step)
	if len(p.Request.Columns) >= 3 && strings.HasPrefix(strings.ToLower(p.Request.Columns[0]), "lat") {
		add("south", 0, step)
		add("north", 0, step)
	}
	if len(p.Request.Columns) == 2 {
		add("source", total/4-step/2, step)
		add("source", 3*total/4-step/2, step)
	}
	add("source", total/2-step/2, step)
	if p.Mode == "socrata" && total > 2000000 {
		add("tail", 0, step)
	} else {
		add("source", total-step, step)
	}
	return out
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	store := flag.String("store", "", "local store with the original expanded samples")
	cohort := flag.String("cohort", "", "file of incomplete expanded sample IDs, one per line")
	editions := flag.Bool("editions", false, "sample additional dated CKAN resources in the same catalogue package")
	online := flag.Bool("online", false, "allow bounded reads on the selected resources")
	only := flag.String("dataset", "", "restrict to one dataset")
	order := flag.String("order", "", "one explicit order for a retry")
	offset := flag.Int("offset", 0, "publisher offset for a retry")
	limit := flag.Int("limit", 100, "row limit for a retry")
	journal := flag.String("analyze", "", "replay a successful NDJSON journal and install verified history IDs")
	bounds := flag.String("boundaries", "", "JSON array of municipal boundary table IDs")
	district := flag.String("district", "", "optional Barcelona district table ID")
	timezone := flag.String("timezone", "Europe/Madrid", "Europe/Madrid or UTC")
	viewer := flag.String("viewer", "", "render an offline history report as HTML")
	flag.Parse()
	if *viewer != "" {
		if flag.NFlag() != 1 || flag.NArg() != 0 {
			return fmt.Errorf("use -viewer by itself")
		}
		return view(*viewer, os.Stdout)
	}
	if *journal != "" {
		if *online || *only != "" || *order != "" || *editions || *bounds == "" {
			return fmt.Errorf("use -analyze with -boundaries and without acquisition flags")
		}
	} else if *bounds != "" || *district != "" || *editions && *order != "" {
		return fmt.Errorf("incompatible analysis or acquisition flags")
	}
	if *store == "" || *cohort == "" || flag.NArg() != 0 || *order != "" && *only == "" {
		return fmt.Errorf("provide -store and -cohort, use -dataset with -order")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	b, err := os.ReadFile(*cohort)
	if err != nil {
		return err
	}
	ids := strings.Fields(string(b))
	if len(ids) < 1 || len(ids) > 128 {
		return fmt.Errorf("expected 1 to 128 sample IDs")
	}
	if *journal != "" {
		return analyze(ctx, *store, ids, *journal, *bounds, *district, *timezone, os.Stdout)
	}
	work := map[string][]job{}
	seen := map[string]bool{}
	enc := json.NewEncoder(os.Stdout)
	for _, id := range ids {
		base, err := portals.HistoryBase(ctx, *store, id)
		if err != nil {
			return err
		}
		key := base.Portal + "/" + base.Request.DatasetID
		if !base.More || base.Request.Offset != 0 || seen[key] {
			return fmt.Errorf("expected distinct incomplete prefixes")
		}
		seen[key] = true
		if *only != "" && *only != base.Request.DatasetID {
			continue
		}
		work[base.Portal] = append(work[base.Portal], job{id, base})
		if !*online {
			if err := enc.Encode(base.Request); err != nil {
				return err
			}
		}
	}
	if len(work) == 0 {
		return fmt.Errorf("no selected datasets")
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
			var next time.Time
			for _, j := range batch {
				capture := func(h portals.HistoryQuery) (portals.HistoryPage, error) {
					if d := time.Until(next); d > 0 {
						select {
						case <-ctx.Done():
							return portals.HistoryPage{}, ctx.Err()
						case <-time.After(d):
						}
					}
					p, err := engine.CaptureHistory(ctx, *store, j.base, h)
					next = time.Now().Add(delay)
					o := observation{Base: j.id, Portal: portal, Dataset: j.base.Request.DatasetID, Page: p}
					if err != nil {
						o.Error = err.Error()
						o.Page.Query = h
						if strings.Contains(o.Error, "rate_limited") {
							next = time.Now().Add(30 * time.Second)
						}
					}
					select {
					case results <- o:
					case <-ctx.Done():
						return p, ctx.Err()
					}
					return p, err
				}
				if *editions {
					for _, h := range editionQueries(j.base) {
						_, _ = capture(h)
					}
					continue
				}
				if *order != "" {
					_, _ = capture(portals.HistoryQuery{Order: *order, Offset: *offset, Limit: *limit, PublisherPoint: j.base.Request.DatasetID == "tasf-thgu" && *order != "count"})
					continue
				}
				total := j.base.Total
				if j.base.Mode == "socrata" {
					p, err := capture(portals.HistoryQuery{Order: "count", Limit: 1})
					if err != nil {
						continue
					}
					total = p.Total
				}
				if total == nil || *total <= 0 || *total > 50000000 {
					select {
					case results <- observation{Base: j.id, Portal: portal, Dataset: j.base.Request.DatasetID, Error: "missing or out-of-range publisher count"}:
					case <-ctx.Done():
						return
					}
					continue
				}
				for _, h := range queries(j.base, *total) {
					if ctx.Err() != nil {
						return
					}
					_, _ = capture(h)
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
	if failures > 0 {
		return fmt.Errorf("%d unsuccessful reads, inspect the journal", failures)
	}
	return ctx.Err()
}

var yearToken = regexp.MustCompile(`(?:19|20)[0-9]{2}`)

func editionQueries(base portals.Result) []portals.HistoryQuery {
	if base.Mode != "ckan_datastore" {
		return nil
	}
	var choices []portals.Resource
	for _, r := range base.Datasets[0].Resources {
		// The 2014 census has different dates and unverified X/Y fields.
		if r.ID == "0dbb7604-7078-44ac-a631-ccb29a9a6216" {
			continue
		}
		if r.ID != base.Request.ResourceID && r.Mode == "ckan_datastore" && yearToken.MatchString(r.Name) {
			choices = append(choices, r)
		}
	}
	if len(choices) == 0 {
		return nil
	}
	sort.SliceStable(choices, func(i, j int) bool {
		a, b := choices[i].Name, choices[j].Name
		if yearToken.FindString(a) != yearToken.FindString(b) {
			return yearToken.FindString(a) < yearToken.FindString(b)
		}
		return a < b
	})
	var out []portals.HistoryQuery
	for _, i := range []int{0, len(choices) / 2, len(choices) - 1} {
		q := portals.HistoryQuery{Order: "source", Limit: 200, ResourceID: choices[i].ID}
		if !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	return out
}
