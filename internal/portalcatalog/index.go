package portalcatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

const format = "portal-catalog/v1"
const folder = "portal-catalogs"
const maxCatalog = 64 << 20

type Index struct {
	Version string  `json:"version"`
	Stats   Stats   `json:"stats"`
	Entries []Entry `json:"entries"`
}
type Stats struct {
	Datasets        int            `json:"datasets"`
	Attempts        int            `json:"attempts"`
	Rows            int            `json:"sample_rows"`
	Columns         int            `json:"profiled_columns"`
	Profiles        int            `json:"profiles"`
	Status          map[string]int `json:"status"`
	Modes           map[string]int `json:"datasets_by_mode"`
	Pairs           map[string]int `json:"pairs_by_mode"`
	CompatiblePairs int            `json:"compatible_pairs"`
}

type Receipt struct {
	CatalogID string `json:"catalog_id"`
	Stats     Stats  `json:"stats"`
}

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }

// ReadAttempts accepts multiple concatenated JSONL passes in chronological
// order. Only known dataset/resource combinations are eligible for indexing.
func ReadAttempts(r io.Reader, seeds []portals.Seed) (map[string][]portals.Attempt, error) {
	byKey := map[string]portals.Seed{}
	for _, s := range seeds {
		byKey[s.Portal+"/"+s.DatasetID] = s
	}
	journal := map[string][]portals.Attempt{}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	for {
		var a portals.Attempt
		if err := dec.Decode(&a); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		q := a.Request
		key := q.Portal + "/" + q.DatasetID
		s, ok := byKey[key]
		_, err := time.Parse(time.RFC3339, a.CheckedAt)
		if err != nil || !ok || a.Code == "" || len(a.URLs) == 0 || len(journal[key]) >= 32 || !slices.ContainsFunc(s.Options, func(v portals.Request) bool {
			return q.ResourceID == v.ResourceID && q.Limit >= 1 && q.Limit <= v.Limit && len(q.Filters) == 0 && q.Offset == 0 && q.Query == "" && q.GroupBy == "" && len(q.Columns) <= 12
		}) {
			return nil, fmt.Errorf("invalid attempt for %s", key)
		}
		if (a.Code == "sampled" || a.Code == "empty") != (a.CaptureID != "") {
			return nil, fmt.Errorf("inconsistent receipt for %s", key)
		}
		journal[key] = append(journal[key], a)
	}
	return journal, nil
}

// Build fails closed on missing attempts, stale source metadata, missing
// captures and changed parser results. Network failures remain observations
// in the operator journal, not independently replayable HTTP responses.
func Build(ctx context.Context, store string, seeds []portals.Seed, journal map[string][]portals.Attempt) (Index, error) {
	var entries []Entry
	if len(seeds) == 0 || len(journal) != len(seeds) {
		return Index{}, fmt.Errorf("expected observations for all %d datasets, received %d", len(seeds), len(journal))
	}
	seen := map[string]bool{}
	for _, s := range seeds {
		if err := ctx.Err(); err != nil {
			return Index{}, err
		}
		key := s.Portal + "/" + s.DatasetID
		attempts := journal[key]
		if len(attempts) == 0 || seen[key] {
			return Index{}, fmt.Errorf("missing or duplicate dataset %s", key)
		}
		seen[key] = true
		e := Entry{Portal: s.Portal, DatasetID: s.DatasetID, Title: s.Title, URL: s.URL, Route: s.Route, Status: "blocked", Attempts: attempts}
		var chosen portals.Result
		for _, a := range attempts {
			if a.CaptureID == "" {
				if !s.MatchesFailure(ctx, a) {
					return Index{}, fmt.Errorf("inconsistent failed route for %s", key)
				}
				continue
			}
			page, err := portals.Replay(ctx, store, portals.Lookup{ID: a.CaptureID})
			if err != nil {
				return Index{}, fmt.Errorf("%s: %w", key, err)
			}
			if len(page.Datasets) != 1 || page.Datasets[0].ID != s.DatasetID || page.Portal != s.Portal || !reflect.DeepEqual(page.Request, a.Request) || !reflect.DeepEqual(page.Sources, a.Sources) || len(page.Sources) < 2 || !s.MatchesSource(page.Sources[0]) || (len(page.Rows) > 0) != (a.Code == "sampled") {
				return Index{}, fmt.Errorf("inconsistent source for %s", key)
			}
			urls := []string{}
			for _, src := range page.Sources[1:] {
				urls = append(urls, src.URL)
			}
			if !slices.Equal(urls, a.URLs) {
				return Index{}, fmt.Errorf("inconsistent data URL for %s", key)
			}
			if len(page.Rows) >= len(chosen.Rows) {
				chosen = page
				e.Status = a.Code
			}
		}
		if e.Status == "blocked" && s.Portal == "generalitat" {
			var err error
			chosen, err = s.Schema()
			if err != nil {
				return Index{}, err
			}
			e.ProfileSource = "metadata"
		} else if e.Status != "blocked" {
			e.Realtime = chosen.Realtime
			e.Rows = len(chosen.Rows)
			e.ResourceID = chosen.Request.ResourceID
			e.SampleMode = chosen.Mode
			e.More = chosen.More
			e.CaptureID = chosen.CaptureID
			e.ProfileSource = e.Status
		}
		if e.ProfileSource != "" {
			p, err := Profile(chosen)
			if err != nil {
				return Index{}, fmt.Errorf("%s: %w", key, err)
			}
			e.Profile = &p
		}
		e.Modes = append([]string{}, Modes(e, e)...)
		entries = append(entries, e)
	}
	return Assemble(entries), nil
}

// Assemble computes the same availability and compatibility statistics for
// a verified sweep or a merged directory with additional local evidence.
func Assemble(entries []Entry) Index {
	stats := Stats{Datasets: len(entries), Status: map[string]int{}, Modes: map[string]int{}, Pairs: map[string]int{}}
	for _, e := range entries {
		if e.Profile != nil {
			stats.Profiles++
			stats.Columns += len(e.Profile.Columns)
		}
		for _, m := range e.Modes {
			stats.Modes[m]++
		}
		stats.Rows += e.Rows
		stats.Attempts += len(e.Attempts)
		stats.Status[e.Status]++
	}
	// Count each unordered pair once. Several modes can apply simultaneously.
	for mode, n := range stats.Modes {
		stats.Pairs[mode] = n * (n - 1) / 2
	}
	for i, e := range entries {
		if len(e.Modes) == 0 {
			continue
		}
		for j := 0; j < i; j++ {
			for _, m := range e.Modes {
				if slices.Contains(entries[j].Modes, m) {
					stats.CompatiblePairs++
					break
				}
			}
		}
	}
	return Index{Version: format, Stats: stats, Entries: entries}
}

func Install(store string, idx Index) (Receipt, error) {
	b, err := json.Marshal(idx)
	if err != nil {
		return Receipt{}, err
	}
	if len(b) > maxCatalog {
		return Receipt{}, fail("budget_exceeded", "catalog exceeds 64 MiB")
	}
	id := snapshot.Hash(b)
	dir := filepath.Join(store, folder)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Receipt{}, err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return Receipt{}, fail("store_error", "invalid catalog directory")
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return Receipt{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Chmod(f.Name(), 0400) != nil {
		return Receipt{}, fail("store_error", "cannot write catalog")
	}
	if err := os.Link(f.Name(), filepath.Join(dir, id+".json")); err != nil {
		if !os.IsExist(err) {
			return Receipt{}, err
		}
		if _, err := load(store, id); err != nil {
			return Receipt{}, err
		}
	}
	return Receipt{CatalogID: id, Stats: idx.Stats}, nil
}
func load(store, id string) (Index, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return Index{}, fail("invalid_request", "expected a catalog_id")
	}
	missing := fail("catalog_not_found", "local portal catalog unavailable")
	dir := filepath.Join(store, folder)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return Index{}, missing
	}
	file := filepath.Join(dir, id+".json")
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return Index{}, missing
	}
	f, err := os.Open(file)
	if err != nil {
		return Index{}, missing
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCatalog+1))
	var idx Index
	if err != nil || len(b) > maxCatalog || snapshot.Hash(b) != id || json.Unmarshal(b, &idx) != nil || idx.Version != format || idx.Stats.Datasets != len(idx.Entries) {
		return Index{}, fail("digest_mismatch", "invalid portal catalog")
	}
	return idx, nil
}

// Cohort returns the frozen space-time population, including entries whose
// keys may be rejected on review or when more rows become available.
func Cohort(store, id string) ([]Entry, error) {
	idx, err := load(store, id)
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, e := range idx.Entries {
		if slices.Contains(e.Modes, "space_time") {
			if e.Status != "sampled" || e.Profile == nil || e.Profile.Space.Selected == nil || e.Profile.Time.Selected == nil {
				return nil, fail("digest_mismatch", "missing sample keys")
			}
			out = append(out, e)
		}
	}
	return out, nil
}
