package explore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/directory"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

type record struct {
	Hit
	terms string
	score int
	entry *portalcatalog.Entry
}
type index struct {
	rows []record
	page Page
}

func (idx *index) add(h Hit, entry *portalcatalog.Entry, terms ...string) {
	h.Category = classify(h)
	corpus := strings.Join([]string{h.Title, h.SourceKey, h.DatasetID, h.CaptureID, h.SnapshotID, h.TableID, h.Publisher, h.City, h.Portal, h.Category, h.Month, h.Year, strings.Join(terms, " ")}, " ")
	if entry != nil && entry.Profile != nil {
		var columns strings.Builder
		for _, c := range entry.Profile.Columns {
			columns.WriteByte(' ')
			columns.WriteString(c.Name)
		}
		corpus += columns.String()
	}
	idx.rows = append(idx.rows, record{Hit: h, entry: entry, terms: " " + catalog.Normalize(corpus) + " "})
}

// Metadata enumeration is shallow and sorted. Raw files are read only by
// explicit preview or compatibility checks. Never follow store links.
func names(root, folder, suffix string) ([]string, error) {
	dir := filepath.Join(root, folder)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, fail("invalid_store", "invalid local directory")
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, fail("invalid_store", "cannot open local directory")
	}
	defer f.Close()
	entries, err := f.ReadDir(4097)
	if err != nil && err != io.EOF || len(entries) > 4096 {
		return nil, fail("budget_exceeded", "directory exceeds 4096 entries or cannot be read")
	}
	var out []string
	for _, ent := range entries {
		id, ok := strings.CutSuffix(ent.Name(), suffix)
		if ok && snapshot.DigestPattern.MatchString(id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (e engine) local(ctx context.Context, root string, f Filters) (index, error) {
	var idx index
	if f.DirectoryID != "" {
		rows, src, err := sourcedir.Entries(ctx, root, f.DirectoryID)
		if err != nil {
			return index{}, err
		}
		for _, r := range rows {
			if err := ctx.Err(); err != nil {
				return index{}, err
			}
			idx.add(Hit{Origin: "directory", DirectoryID: f.DirectoryID, API: r.API, Status: "metadata_only", Portal: r.Portal, DatasetID: r.ID, Title: r.Title, URL: r.Endpoint, AccessDate: src.AccessDate}, nil, r.API, r.Route)
		}
	}
	if f.Origin == "" || f.Origin == "snapshot" || f.Origin == "pack" {
		if err := e.localSources(ctx, root, &idx, f); err != nil {
			return index{}, err
		}
	}
	if f.Origin == "" || f.Origin == "table" {
		ids, err := names(root, tables.TableDir, "")
		if err != nil {
			return index{}, err
		}
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return index{}, err
			}
			pin, err := tables.ReadPin(root, id)
			if err != nil {
				return index{}, err
			}
			idx.add(Hit{Origin: "table", Status: "local_pin", DatasetID: pin.DatasetID, Title: pin.DatasetID, TableID: id, URL: pin.URL, AccessDate: pin.AccessDate}, nil, pin.Format, strings.Join(pin.Columns, " "))
		}
	}
	if f.Origin == "" || f.Origin == "catalog" {
		id := f.CatalogID
		if id == "" {
			ids, err := names(root, "portal-catalogs", ".json")
			if err != nil {
				return index{}, err
			}
			if len(ids) > 1 {
				return index{}, fail("ambiguous_catalog", "select catalog_id or a non-catalog origin")
			}
			if len(ids) > 0 {
				id = ids[0]
			}
		}
		if id != "" {
			entries, err := portalcatalog.ReadIndex(root, id)
			if err != nil {
				return index{}, err
			}
			if len(entries.Entries) > 50000 {
				return index{}, fail("budget_exceeded", "directory exceeds 50000 records")
			}
			idx.page.CatalogID = id
			for i := range entries.Entries {
				if err := ctx.Err(); err != nil {
					return index{}, err
				}
				v := &entries.Entries[i]
				idx.add(Hit{Origin: "catalog", Status: v.Status, Portal: v.Portal, DatasetID: v.DatasetID, Title: v.Title, URL: v.URL, AccessDate: v.AccessDate, CaptureID: v.CaptureID, SnapshotID: v.SnapshotID, TableID: v.TableID, ResourceID: v.ResourceID, Modes: v.Modes}, v)
			}
		}
	}
	return idx, nil
}
func (e engine) localSources(ctx context.Context, root string, idx *index, f Filters) error {
	inv, err := inventory.Installed(ctx, root, "", f.Month, "")
	if err != nil {
		return err
	}
	idx.page.Problems = len(inv.Problems)
	local := map[string][]snapshot.Snapshot{}
	for _, v := range inv.Items {
		if v.Access.Namespace == "root" {
			local[v.Snapshot.Source.Input.File] = append(local[v.Snapshot.Source.Input.File], v.Snapshot)
		}
	}
	metadata := map[string]catalog.Dataset{}
	for _, p := range e.packs {
		for _, v := range p.Catalog {
			metadata[v.ID] = v
		}
	}
	// Keep registered aliases in the selected language. Topic labels remain
	// stable even when a client switches the alias language.
	describe := func(h *Hit, pr *snapshot.Profile, file string) []string {
		names := []string{file}
		if pr != nil {
			h.Title = pr.Title
			names = append(names, catalog.ProfileTerms(h.DatasetID, pr, f.Language)...)
			names = append(names, pr.Columns...)
		} else if m, ok := metadata[h.DatasetID]; ok {
			h.Title = m.Title
			if h.Publisher == "" {
				h.Publisher = m.Publisher
			}
			names = append(names, m.Name)
			for _, lang := range []string{"en", "es", "ca", "ru"} {
				if f.Language == "" || f.Language == lang {
					names = append(names, m.Aliases[lang]...)
				}
			}
		}
		if h.Title == "" {
			h.Title = file
		}
		return names
	}
	pinned := map[string]bool{}
	if f.Origin != "snapshot" {
		for _, p := range e.packs {
			releases := map[string]bool{}
			for _, s := range p.Sources {
				releases[s.DatasetID] = true
				if err := ctx.Err(); err != nil {
					return err
				}
				h := Hit{Origin: "pack", SourceKey: s.Key, City: p.City, Month: s.Month, DatasetID: s.DatasetID, Publisher: s.Publisher, AccessDate: s.AccessDate, URL: s.Input.URL, Status: "metadata_only"}
				if s.Profile != nil {
					h.Year = s.Profile.Edition
				}
				for _, v := range directory.Versions(local[s.Input.File], s) {
					if v.Source.Input.SHA256 == s.Input.SHA256 {
						h.Status = "installed"
						h.AccessDate = v.Source.AccessDate
						h.SnapshotID = v.ID
						h.Namespace = "root"
						pinned[v.ID] = true
						break
					}
				}
				terms := describe(&h, s.Profile, s.Input.File)
				idx.add(h, nil, terms...)
			}
			// A registered series may be discoverable without an installable release.
			// Preserve the absence of a source key for that distinction.
			for _, d := range p.Catalog {
				if releases[d.ID] {
					continue
				}
				h := Hit{Origin: "pack", City: p.City, DatasetID: d.ID, Publisher: d.Publisher, URL: d.URL, AccessDate: d.AccessDate, Status: "metadata_only"}
				terms := describe(&h, nil, d.Name)
				idx.add(h, nil, terms...)
			}
		}
	}
	if f.Origin == "pack" {
		return nil
	}
	for _, v := range inv.Items {
		m := v.Snapshot.Source
		if m.Input.Synthetic || v.Access.Namespace == "root" && pinned[v.Snapshot.ID] {
			continue
		}
		h := Hit{Origin: "snapshot", SnapshotID: v.Snapshot.ID, Namespace: v.Access.Namespace, City: v.City, Month: m.DeclaredMonth, Year: v.Year, DatasetID: m.DatasetID, Publisher: m.Publisher, AccessDate: m.AccessDate, URL: m.Input.URL, Status: "installed"}
		terms := describe(&h, m.Profile, m.Input.File)
		idx.add(h, nil, append(terms, m.Measurement, v.Access.Scope)...)
	}
	return nil
}

// Live calls must pass the active host's configured browse tool. One failed
// portal does not discard the local results or other successful pages.
func (e engine) live(ctx context.Context, root string, q SearchRequest, idx *index) error {
	for _, name := range q.LivePortals {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, _ := json.Marshal(portals.Request{Portal: name, Query: q.Query, Limit: 20})
		call, cancel := context.WithTimeout(ctx, 25*time.Second)
		v, err := e.browse.RunContext(call, root, b)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		row := LivePage{Portal: name}
		if err != nil {
			row.Error = inventory.CodeOf(err)
		} else {
			res, ok := v.(portals.Result)
			if !ok || res.Portal != name || len(res.Datasets) > 20 {
				return fail("invalid_response", "unexpected portal search result")
			}
			row.Count, row.More, row.Sources = len(res.Datasets), res.More, res.Sources
			for _, ds := range res.Datasets {
				idx.add(Hit{Origin: "live", Status: "publisher_metadata", DatasetID: ds.ID, Title: ds.Title, Publisher: ds.Publisher, Portal: name, URL: ds.URL}, nil)
			}
		}
		idx.page.Live = append(idx.page.Live, row)
	}
	return nil
}
