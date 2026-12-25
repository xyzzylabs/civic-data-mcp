package portals

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const historyVersion = "portal-history/v1"

type HistoryManifest struct {
	Version      string        `json:"version"`
	BaseSampleID string        `json:"base_sample_id"`
	Pages        []HistoryPage `json:"pages"`
}
type History struct {
	ID           string
	Manifest     HistoryManifest
	Base         Result
	Combined     Result
	Indices      [][]int
	Added        []int
	Sampled      int
	PrimaryRows  int
	PrimaryTotal int
	Resources    int
}

func InstallHistory(ctx context.Context, root, baseID string, pages []HistoryPage) (*History, error) {
	m := HistoryManifest{historyVersion, baseID, pages}
	h, err := rebuildHistory(ctx, root, m)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	h.ID, err = putHistoryBytes(root, historyManifests, data, maxOutput)
	return h, err
}

func ReadHistory(ctx context.Context, root, id string) (*History, error) {
	b, err := historyBytes(root, historyManifests, id, maxOutput)
	if err != nil {
		return nil, err
	}
	var m HistoryManifest
	if !tabular.UniqueJSON(b) || json.Unmarshal(b, &m) != nil || m.Version != historyVersion {
		return nil, fail("digest_mismatch", "invalid history manifest")
	}
	h, err := rebuildHistory(ctx, root, m)
	if err != nil {
		return nil, err
	}
	h.ID = id
	return h, nil
}

// Replay raw receipts, then collapse identical occurrences of the same native
// row within the same resource. Equal coordinates and dates are not row IDs.
func rebuildHistory(ctx context.Context, root string, m HistoryManifest) (*History, error) {
	if len(m.Pages) < 2 || len(m.Pages) > 24 {
		return nil, fail("invalid_request", "history requires 2 to 24 pages including count receipts")
	}
	base, err := HistoryBase(ctx, root, m.BaseSampleID)
	if err != nil {
		return nil, err
	}
	h := &History{Base: base, Manifest: m, Combined: base}
	combined := &h.Combined
	combined.Version = historyVersion
	combined.Rows = nil
	combined.Total = nil
	combined.Sources = slices.Clone(base.Sources[:1])
	combined.NextOffset = nil
	combined.Note = "Distinct observed resource and native row IDs in the supplied history pages."

	seen := map[HistoryQuery]bool{}
	totals := map[string]int{}
	pages := 0
	type key struct{ resource, id string }
	index := map[key]int{}
	size := 0
	for _, page := range m.Pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if seen[page.Query] {
			return nil, fail("invalid_request", "duplicate history request")
		}
		seen[page.Query] = true
		b, err := historyBytes(root, historyBodies, page.Source.SHA256, maxResponse)
		if err != nil {
			return nil, err
		}
		size += len(b)
		if size > 48<<20 {
			return nil, fail("budget_exceeded", "history exceeds 48 MiB")
		}
		replay, rows, err := decodeHistory(ctx, base, page.Query, payload{page.Source, b})
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(replay, page) {
			return nil, fail("digest_mismatch", "history receipt or row count differs")
		}
		resource := base.Request.ResourceID
		if page.Query.ResourceID != "" {
			resource = page.Query.ResourceID
		}
		if base.Mode != "socrata" && page.Total == nil {
			return nil, fail("inconsistent_history", "missing exact publisher total")
		}
		if page.Total != nil {
			if n, ok := totals[resource]; ok && n != *page.Total {
				return nil, fail("inconsistent_history", "publisher total changed across pages")
			}
			totals[resource] = *page.Total
		}
		if page.Query.Order != "count" && resource == base.Request.ResourceID && len(rows) > 0 {
			pages++
		}
		combined.Sources = append(combined.Sources, page.Source)
		before := len(combined.Rows)
		var ids []int
		for _, row := range rows {
			id, _ := historyRowID(row)
			delete(row, "_id")
			k := key{resource, id}
			i, found := index[k]
			if found {
				if !reflect.DeepEqual(combined.Rows[i], row) {
					return nil, fail("inconsistent_history", "same native row changed between pages")
				}
			} else {
				i = len(combined.Rows)
				index[k] = i
				combined.Rows = append(combined.Rows, row)
				if resource == base.Request.ResourceID {
					h.PrimaryRows++
				}
			}
			ids = append(ids, i)
		}
		h.Sampled += len(rows)
		if h.Sampled > 5000 || len(combined.Rows) > 3500 {
			return nil, fail("budget_exceeded", "too many history rows")
		}
		h.Indices = append(h.Indices, ids)
		h.Added = append(h.Added, len(combined.Rows)-before)
	}
	counts := map[string]int{}
	for k := range index {
		counts[k.resource]++
	}
	for resource, n := range counts {
		if n > totals[resource] {
			return nil, fail("inconsistent_history", "more unique IDs than published rows")
		}
	}
	h.PrimaryTotal = totals[base.Request.ResourceID]
	h.Resources = len(totals)
	if pages < 2 || h.PrimaryTotal < 1 || h.PrimaryRows > h.PrimaryTotal {
		return nil, fail("inconsistent_history", "expected two nonempty primary pages and a consistent publisher count")
	}
	for _, page := range m.Pages {
		if page.Query.Order == "source" || page.Query.Order == "tail" {
			resource := base.Request.ResourceID
			if page.Query.ResourceID != "" {
				resource = page.Query.ResourceID
			}
			total, ok := totals[resource]
			if !ok || page.Rows != min(page.Query.Limit, max(0, total-page.Query.Offset)) {
				return nil, fail("inconsistent_history", "source page disagrees with publisher total")
			}
		}
	}
	combined.More = h.PrimaryRows < h.PrimaryTotal || h.Resources != 1
	if h.Resources == 1 {
		combined.Total = count(h.PrimaryTotal)
	}
	return h, nil
}

// ReadSampleSet accepts the two namespaces but never falls back from an
// integrity error. The second return value describes historical inputs.
func ReadSampleSet(ctx context.Context, root, id string) (Result, *History, error) {
	p, err := ReadSample(ctx, root, id)
	if e, ok := err.(*snapshot.Error); ok && e.Code == "sample_not_found" {
		h, other := ReadHistory(ctx, root, id)
		if other == nil {
			return h.Combined, h, nil
		}
		if e, ok := other.(*snapshot.Error); !ok || e.Code != "history_not_found" {
			return Result{}, nil, other
		}
	}
	return p, nil, err
}
