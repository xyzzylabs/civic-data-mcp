package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

type analysisOptions struct {
	journal, boundaries string
	timezone, grain     string
	radius              float64
}

func (a *analysisOptions) flags(f *flag.FlagSet) {
	f.StringVar(&a.journal, "analyze", "", "offline analysis of a successful NDJSON observation per cohort dataset")
	f.StringVar(&a.boundaries, "boundaries", "", "JSON array of local municipal boundary table IDs for -analyze")
	f.Float64Var(&a.radius, "radius", 1000, "analysis point radius in metres (1..10000)")
	f.StringVar(&a.timezone, "timezone", "Europe/Madrid", "analysis timezone (Europe/Madrid or UTC)")
	f.StringVar(&a.grain, "grain", "", "analysis grain (year, semester, quarter, month, day, hour). Defaults to the finest common grain per pair")
}

func (a analysisOptions) validate(f *flag.FlagSet) error {
	var download, analyze bool
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "online", "dataset", "limit":
			download = true
		case "analyze", "boundaries", "radius", "timezone", "grain":
			analyze = true
		}
	})
	if !analyze {
		return nil
	}
	if download || a.journal == "" || a.boundaries == "" {
		return fmt.Errorf("provide -analyze and -boundaries together without -online, -dataset or -limit")
	}
	if !(a.radius >= 1 && a.radius <= 10000) || a.timezone != "Europe/Madrid" && a.timezone != "UTC" ||
		!slices.Contains([]string{"", "hour", "day", "month", "quarter", "semester", "year"}, a.grain) {
		return fmt.Errorf("invalid analysis radius, timezone or grain")
	}
	return nil
}

type analysisReport struct {
	CatalogID         string                `json:"catalog_id"`
	TerritoryTableIDs []string              `json:"territory_table_ids"`
	Timezone          string                `json:"timezone"`
	PairRadiusM       float64               `json:"pair_radius_m"`
	Grain             string                `json:"grain,omitempty"`
	Coverage          []portaljoin.Coverage `json:"coverage"`
	Pairs             []portaljoin.PairPlan `json:"pairs"`
}

// The acquisition journal is concurrent. Recover the catalogue order before
// preparing any pairs, and reject failures, duplicates and partial cohorts.
func readObservations(r io.Reader, catalogID string, entries []portalcatalog.Entry) ([]observation, error) {
	if len(entries) == 0 || !snapshot.DigestPattern.MatchString(catalogID) {
		return nil, fmt.Errorf("expected a nonempty verified catalogue cohort")
	}
	index := make(map[string]int, len(entries))
	for i, e := range entries {
		if _, exists := index[e.CaptureID]; exists || !snapshot.DigestPattern.MatchString(e.CaptureID) {
			return nil, fmt.Errorf("invalid or duplicate catalogue capture")
		}
		index[e.CaptureID] = i
	}
	out := make([]observation, len(entries))
	seen := map[string]bool{}
	scan := bufio.NewScanner(r)
	for n := 1; scan.Scan(); n++ {
		var o observation
		d := json.NewDecoder(bytes.NewReader(scan.Bytes()))
		d.DisallowUnknownFields()
		if !tabular.UniqueJSON(scan.Bytes()) || d.Decode(&o) != nil {
			return nil, fmt.Errorf("invalid journal JSON at line %d", n)
		}
		i, ok := index[o.CaptureID]
		if !ok || o.CatalogID != catalogID || o.Error != "" || !snapshot.DigestPattern.MatchString(o.SampleID) ||
			seen[o.SampleID] || o.Source == nil || !validReceipt(o.CheckedAt, *o.Source) {
			return nil, fmt.Errorf("invalid, duplicate or unbound observation at line %d", n)
		}
		q := o.Request
		if q.Limit < 1 || q.Limit > 500 || !reflect.DeepEqual(q, projection(entries[i], q.Limit)) ||
			o.Rows < 1 || o.Rows > q.Limit || o.More && o.Rows != q.Limit {
			return nil, fmt.Errorf("inconsistent projection or page size at line %d", n)
		}
		out[i] = o
		seen[o.SampleID] = true
		delete(index, o.CaptureID)
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if len(index) > 0 {
		return nil, fmt.Errorf("missing observations for %d of %d datasets", len(index), len(entries))
	}
	return out, nil
}

func validReceipt(checkedAt string, s portals.Source) bool {
	when, err := time.Parse(time.RFC3339, checkedAt)
	if err != nil || s.Bytes < 1 || s.Bytes > 8<<20 || !snapshot.DigestPattern.MatchString(s.SHA256) || s.Extract != nil || s.ResolvedURL != "" {
		return false
	}
	// The receipt is dated at completion. A read may span UTC midnight.
	if s.AccessDate != when.UTC().Format(time.DateOnly) && s.AccessDate != when.UTC().Add(5*time.Minute).Format(time.DateOnly) {
		return false
	}
	u, err := url.Parse(s.URL)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// ReadSample verifies the generated endpoint and raw digest during preparation.
// Bind its two receipts independently to the frozen catalogue and the journal.
func matchesScope(e portalcatalog.Entry, o observation, scope portaljoin.Scope) bool {
	if scope.Portal != e.Portal || scope.DatasetID != e.DatasetID || scope.Mode != e.SampleMode ||
		scope.SampleID != o.SampleID || !reflect.DeepEqual(scope.Query, o.Request) || scope.Rows != o.Rows ||
		scope.More != o.More || scope.Complete != !o.More || len(scope.SampleSources) != 2 ||
		!reflect.DeepEqual(&scope.SampleSources[1], o.Source) {
		return false
	}
	return slices.ContainsFunc(e.Attempts, func(a portals.Attempt) bool {
		return a.CaptureID == e.CaptureID && a.Code == "sampled" && len(a.Sources) == 2 &&
			reflect.DeepEqual(a.Sources[0], scope.SampleSources[0])
	})
}

func (a analysisOptions) run(ctx context.Context, store, catalogID string, entries []portalcatalog.Entry, w io.Writer) error {
	f, err := os.Open(a.journal)
	if err != nil {
		return err
	}
	observations, err := readObservations(f, catalogID, entries)
	f.Close()
	if err != nil {
		return err
	}
	b, err := os.ReadFile(a.boundaries)
	if err != nil {
		return err
	}
	var ids []string
	if err := json.Unmarshal(b, &ids); err != nil {
		return fmt.Errorf("invalid boundary table ID list: %w", err)
	}
	territories, err := portaljoin.LoadTerritories(ctx, store, ids)
	if err != nil {
		return err
	}
	report := analysisReport{CatalogID: catalogID, TerritoryTableIDs: territories.IDs(), Timezone: a.timezone,
		PairRadiusM: a.radius, Grain: a.grain, Pairs: []portaljoin.PairPlan{}}
	prepared := make([]*portaljoin.PreparedCoverage, len(entries))
	for i, o := range observations {
		p, err := portaljoin.PrepareCoverage(ctx, store, o.SampleID, a.timezone, territories)
		if err != nil {
			return fmt.Errorf("coverage for %s: %w", entries[i].DatasetID, err)
		}
		if !matchesScope(entries[i], o, p.Coverage.Scope) {
			return fmt.Errorf("sample differs from the frozen source or journal for %s", entries[i].DatasetID)
		}
		prepared[i] = p
		report.Coverage = append(report.Coverage, p.Coverage)
	}
	for i, left := range prepared {
		for _, right := range prepared[i+1:] {
			plan, err := portaljoin.Recommend(ctx, left, right, a.radius, a.grain, true)
			if err != nil {
				return fmt.Errorf("pair %s and %s: %w", left.Coverage.Scope.DatasetID, right.Coverage.Scope.DatasetID, err)
			}
			report.Pairs = append(report.Pairs, plan)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(report)
}
