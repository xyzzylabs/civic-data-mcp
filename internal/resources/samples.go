package resources

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Sample is evidence about one saved query. Its observation date can differ
// from both metadata dates. It never advances the file verification level.
type Sample struct {
	DatasetID              string `json:"dataset_id"`
	Status                 string `json:"status"`
	ResourceID             string `json:"resource_id,omitempty"`
	CaptureID              string `json:"capture_id,omitempty"`
	AccessDate             string `json:"access_date,omitempty"`
	Rows                   int    `json:"rows"`
	More                   bool   `json:"more"`
	PublisherListsResource bool   `json:"publisher_lists_resource"`
	ListingListsResource   bool   `json:"listing_lists_resource"`
}
type ReplayReport struct {
	Version   string         `json:"version"`
	IndexID   string         `json:"index_id"`
	CatalogID string         `json:"catalog_id"`
	Listing   string         `json:"listing"`
	Counts    map[string]int `json:"counts"`
	Rows      []Sample       `json:"rows"`
	Digest    string         `json:"result_sha256,omitempty"`
}

func (v *inventory) samples(ctx context.Context, store, catalog string, ids []string) (map[string]Sample, error) {
	index, err := portalcatalog.ReadIndex(store, catalog)
	if err != nil {
		return nil, err
	}
	entries := map[string]portalcatalog.Entry{}
	for _, e := range index.Entries {
		pub := v.publisher[e.DatasetID].data
		if pub == nil || pub.Identifier != e.URL {
			continue
		}
		if _, ok := entries[e.DatasetID]; ok {
			return nil, invalid("ambiguous sample catalog identity")
		}
		entries[e.DatasetID] = e
	}
	budget := int64(128 << 20)
	out := map[string]Sample{}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := out[id]; ok {
			continue
		}
		e, ok := entries[id]
		if !ok {
			out[id] = Sample{DatasetID: id, Status: "not_matched"}
			continue
		}
		if e.CaptureID == "" {
			out[id] = Sample{DatasetID: id, Status: "no_capture"}
			continue
		}
		if !snapshot.DigestPattern.MatchString(e.CaptureID) {
			return nil, invalid("invalid saved capture ID")
		}
		info, err := os.Lstat(filepath.Join(store, "portal-pages", e.CaptureID+".json"))
		if err != nil || !info.Mode().IsRegular() {
			return nil, fail("capture_not_found", "missing sample")
		}
		budget -= info.Size()
		if budget < 0 {
			return nil, fail("budget_exceeded", "sample replay exceeds byte limit")
		}
		p, err := portals.Replay(ctx, store, portals.Lookup{ID: e.CaptureID})
		if err != nil {
			return nil, err
		}
		if p.Portal != e.Portal || p.Request.DatasetID != id || p.Request.ResourceID != e.ResourceID || len(p.Rows) != e.Rows || len(p.Sources) == 0 || !slices.ContainsFunc(p.Datasets, func(d portals.Dataset) bool { return d.ID == id && d.URL == e.URL }) {
			return nil, fail("digest_mismatch", "saved sample identity differs from catalog")
		}
		s := Sample{DatasetID: id, Status: "sample_checked", ResourceID: e.ResourceID, CaptureID: e.CaptureID, AccessDate: p.Sources[len(p.Sources)-1].AccessDate, Rows: len(p.Rows), More: p.More}
		s.PublisherListsResource = hasResource(v.publisher[id].data, s.ResourceID)
		if s.Rows == 0 {
			s.Status = "empty_sample"
		}
		out[id] = s
	}
	return out, nil
}
func hasResource(d *Dataset, id string) bool {
	return d != nil && id != "" && slices.ContainsFunc(d.Resources, func(r Resource) bool { return r.ID == id })
}

// Replay is an offline operator check across one complete listing, with no
// data values in the receipt. An unmatched row remains in the denominator.
func Replay(ctx context.Context, root, id, store, catalog, listing string) (ReplayReport, error) {
	v, err := load(ctx, root, id)
	if err != nil {
		return ReplayReport{}, err
	}
	var ds []Dataset
	for _, c := range v.index.Catalogs {
		if c.ID == listing {
			ds = c.Datasets
		}
	}
	if len(ds) < 1 || len(ds) > 1024 {
		return ReplayReport{}, invalid("expected a listing with 1 to 1024 datasets")
	}
	ids := []string{}
	for _, d := range ds {
		if p := v.publisher[d.ID].data; p != nil && p.Identifier == d.Identifier {
			ids = append(ids, d.ID)
		}
	}
	samples, err := v.samples(ctx, store, catalog, ids)
	if err != nil {
		return ReplayReport{}, err
	}
	out := ReplayReport{Version: "resource-replay/v1", IndexID: id, CatalogID: catalog, Listing: listing, Counts: map[string]int{}}
	for i, d := range ds {
		s, ok := samples[d.ID]
		if !ok {
			s = Sample{DatasetID: d.ID, Status: "not_matched"}
		}
		s.ListingListsResource = hasResource(&ds[i], s.ResourceID)
		out.Counts[s.Status]++
		out.Rows = append(out.Rows, s)
	}
	out.Digest = seal(out)
	return out, nil
}
