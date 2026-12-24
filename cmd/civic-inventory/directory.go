package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// A discovery directory may contain a subset of the bulk catalogues.
// Curated publishers are enumerated by the same registry as the live engine.
func (v *inventory) expand(ctx context.Context, dir string) error {
	manifests, err := filepath.Glob(filepath.Join(dir, "*-sources.json"))
	if err != nil {
		return err
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("invalid discovery directory")
	}
	for _, p := range v.Supported {
		seeds := portals.CuratedSeeds(p)
		if portals.DiscoveryURL(p, 0) != "" {
			file := filepath.Join(dir, p+"-sources.json")
			i := slices.Index(manifests, file)
			if i < 0 {
				continue
			}
			manifests = slices.Delete(manifests, i, i+1)
			seeds, err = portals.LoadDiscovery(dir, p)
			if err != nil {
				return err
			}
		}
		if len(seeds) == 0 {
			continue
		}
		for _, s := range seeds {
			k := key{p, s.DatasetID}
			if v.items[k] != nil {
				return fmt.Errorf("repeated publisher identity %v", k)
			}
			status := "unscanned"
			if len(s.Options) == 0 {
				status = "metadata_only"
			}
			v.items[k] = &source{key: k, Title: s.Title, URL: s.URL, Status: status}
			v.entries[k] = portalcatalog.Entry{Portal: p, DatasetID: s.DatasetID, Title: s.Title, URL: s.URL, Status: status, Route: s.Route, AccessDate: s.MetadataSource.AccessDate, Modes: []string{}}
		}
		if seeds[0].Route == "curated" {
			continue
		}
		f, err := os.Open(filepath.Join(dir, p+"-attempts.ndjson"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		journal, err := portalcatalog.ReadAttempts(f, seeds)
		f.Close()
		if err != nil {
			return err
		}
		if len(journal) == 0 {
			continue
		}
		var checked []portals.Seed
		for _, s := range seeds {
			if len(journal[p+"/"+s.DatasetID]) != 0 {
				checked = append(checked, s)
			}
		}
		store := filepath.Join(dir, "store")
		idx, err := portalcatalog.Build(ctx, store, checked, journal)
		if err != nil {
			return err
		}
		for _, e := range idx.Entries {
			k := key{e.Portal, e.DatasetID}
			v.items[k].Status = e.Status
			v.items[k].CaptureID = e.CaptureID
			e.AccessDate = v.entries[k].AccessDate
			v.entries[k] = e
			if e.CaptureID != "" {
				v.locations[e.CaptureID] = store
			}
			if e.Status == "blocked" || e.Status == "empty" {
				v.issues[k] = diagnosis(e)
			}
		}
	}
	if len(manifests) != 0 {
		return fmt.Errorf("unrecognized discovery manifest %s", filepath.Base(manifests[0]))
	}
	return nil
}

// Prefer an observed feed over an old FGC file pointer. For duplicate
// encodings of the same snapshot use the binary version.
func preferRT(old, next *portals.RTInfo) bool {
	if old == nil {
		return true
	}
	if old.Timestamp != next.Timestamp {
		return old.Timestamp < next.Timestamp
	}
	if old.Encoding != next.Encoding {
		return next.Encoding == "protobuf"
	}
	return old.FetchedAt < next.FetchedAt
}

// The original census remains unchanged. Prefer its selected nonempty page,
// then an independently replayed capture. A table or snapshot can establish
// row access without being a portal page or an automatic join candidate.
func (v *inventory) install(ctx context.Context, store string, r report) (portalcatalog.Receipt, error) {
	var entries []portalcatalog.Entry
	for _, group := range [][]*source{r.WithRows, r.WithoutRows} {
		for _, s := range group {
			if err := ctx.Err(); err != nil {
				return portalcatalog.Receipt{}, err
			}
			e, ok := v.entries[s.key]
			if !ok {
				e = portalcatalog.Entry{Portal: s.Portal, DatasetID: s.DatasetID, Title: s.Title, URL: s.URL, Status: s.Status, Route: "inventory", Modes: []string{}}
			}
			if e.Title == "" {
				e.Title = s.DatasetID
			}
			id := e.CaptureID
			if len(s.Snapshots) > 0 {
				e.SnapshotID = s.Snapshots[0]
			}
			if len(s.Tables) > 0 {
				e.TableID = s.Tables[0]
			}
			if s.Status != "sampled" {
				if len(s.Pages) > 0 {
					id = s.Pages[0]
				} else if s.hasRows() {
					e.Status, e.Route, e.CaptureID, e.ProfileSource, e.Profile, e.Modes = "local_rows", "local", "", "", nil, []string{}
					id = ""
				}
			}
			if s.rtID != "" && (e.Realtime == nil || preferRT(e.Realtime, s.rtInfo)) {
				id = s.rtID
			}
			if id != "" {
				from := v.locations[id]
				if from == "" {
					return portalcatalog.Receipt{}, fmt.Errorf("missing store for %s", id)
				}
				page, err := portals.CopyCapture(ctx, from, store, id)
				if err != nil {
					return portalcatalog.Receipt{}, err
				}
				if id != e.CaptureID {
					if page.Portal != e.Portal || len(page.Datasets) != 1 || len(page.Rows) == 0 || len(page.Sources) == 0 || page.Request.GroupBy != "" || pageKey(page.Request) != s.key && page.Datasets[0].ID != e.DatasetID {
						return portalcatalog.Receipt{}, fmt.Errorf("mismatched extra capture %s", id)
					}
					profile, err := portalcatalog.Profile(page)
					if err != nil {
						return portalcatalog.Receipt{}, fmt.Errorf("profile %s: %w", id, err)
					}
					e.Status, e.Route, e.ProfileSource, e.Profile = "sampled", "replay", "replay", &profile
					e.CaptureID, e.SampleMode, e.ResourceID, e.Rows, e.More = id, page.Mode, page.Request.ResourceID, len(page.Rows), page.More
					e.Modes = append([]string{}, portalcatalog.Modes(e, e)...)
				}
				if page.Realtime != nil {
					e.Realtime = page.Realtime
					if len(page.Datasets[0].Resources) == 1 {
						e.ResourceID = page.Datasets[0].Resources[0].ID
					}
				}
				e.AccessDate = page.Sources[len(page.Sources)-1].AccessDate
			}
			entries = append(entries, e)
		}
	}
	idx := portalcatalog.Assemble(entries)
	if idx.Stats.Datasets != r.Totals.Known || idx.Stats.Status["sampled"]+idx.Stats.Status["local_rows"] != r.Totals.WithRows {
		return portalcatalog.Receipt{}, fmt.Errorf("inconsistent evidence counts")
	}
	return portalcatalog.Install(store, idx)
}
