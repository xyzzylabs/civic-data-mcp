package indicators

import (
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/directory"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

func (e library) packSources(ctx context.Context, root, kind string) ([]SemanticSource, error) {
	var out []SemanticSource
	if kind == "mapping" {
		defs, err := tableEntries(root)
		if err != nil {
			return nil, err
		}
		byKey := map[string]int{}
		for _, d := range defs {
			i, ok := byKey[d.SourceKey]
			if !ok {
				i = len(out)
				byKey[d.SourceKey] = i
				out = append(out, SemanticSource{Reference: Reference{SourceKey: d.SourceKey, Dataset: d.Dataset, Title: d.SourceKey, Publisher: d.Publisher, PublisherField: "operator", URL: d.SourceURL, Date: d.AccessDate}, Availability: "local_pin", TableID: d.TableID, SHA: d.InputSHA})
			}
			s := &out[i]
			if s.Publisher != d.Publisher {
				return nil, invalid("conflicting publisher labels for a mapping source")
			}
			s.defs = append(s.defs, d)
			s.Measures = append(s.Measures, Measure{ID: d.Indicator, Field: d.SourceField, Label: d.Label, Unit: d.SourceUnit, Grain: d.Grain, Method: d.Method, Universe: d.Universe, Quality: d.Quality, Role: "measurement", Basis: "operator"})
		}
		return out, nil
	}
	// The pack is usable without data. Only a pinned installed XVPCA table
	// can establish which pollutants, stations and units are present.
	var local []snapshot.Snapshot
	var loaded bool
	for _, p := range e {
		index := map[string]catalog.Dataset{}
		for _, m := range p.Catalog {
			index[m.ID] = m
		}
		releases := map[string]bool{}
		for _, src := range p.Sources {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			releases[src.DatasetID] = true
			m := index[src.DatasetID]
			title := m.Title
			publisher := src.Publisher
			if publisher == "" {
				publisher = m.Publisher
			}
			if src.Profile != nil {
				title = src.Profile.Title
			}
			if title == "" {
				title = src.Input.File
			}
			v := SemanticSource{Reference: Reference{SourceKey: src.Key, Dataset: src.DatasetID, Title: title, URL: src.Input.URL, Date: src.AccessDate, Publisher: publisher}, SHA: src.Input.SHA256, Availability: "pinned_release", City: p.City, Month: src.Month, Measures: packSemantics(p, src)}
			if publisher != "" {
				v.PublisherField = "pack"
			}
			if src.DatasetID == "pack:"+p.City+":air" {
				if !loaded {
					var err error
					local, err = snapshot.List(root)
					if err != nil {
						return nil, err
					}
					loaded = true
				}
				for _, snap := range directory.Versions(local, src) {
					if snap.Source.Input.SHA256 != src.Input.SHA256 {
						continue
					}
					observed, err := installedAir(ctx, root, p, src, snap)
					if err != nil {
						return nil, err
					}
					for _, d := range observed {
						v.defs = append(v.defs, entry{Definition: d})
						v.Measures = append(v.Measures, Measure{ID: d.Indicator, Field: d.SourceField, Label: d.Label, Unit: d.SourceUnit, Grain: d.Grain, Method: d.Method, Universe: d.Universe, Quality: d.Quality, Role: "measurement", Basis: "adapter"})
					}
					break
				}
			}
			for _, d := range nativeDefinitions(p, src) {
				v.defs = append(v.defs, entry{Definition: d})
			}
			out = append(out, v)
		}
		for _, m := range p.Catalog {
			if releases[m.ID] {
				continue
			}
			out = append(out, SemanticSource{Reference: Reference{Dataset: m.ID, Publisher: m.Publisher, PublisherField: "pack", Title: m.Title, URL: m.URL, Date: m.AccessDate}, City: p.City, Availability: "metadata_only", Measures: packSemantics(p, regions.Source{DatasetID: m.ID})})
		}
	}
	return out, nil
}

func (s *SemanticSource) fields(cols []portalcatalog.Column) {
	if len(cols) == 0 {
		return
	}
	s.ProfileColumns = len(cols)
	info := item(portalcatalog.Entry{Profile: &portalcatalog.Fields{Columns: cols}})
	s.Schema, s.Names = info.Schema, info.Names
	for _, c := range cols {
		s.Measures = append(s.Measures, fieldSemantic(c.Name, c.DeclaredType))
	}
}
func (s *SemanticSource) names(names []string) {
	cols := make([]portalcatalog.Column, len(names))
	for i, k := range names {
		cols[i].Name = k
	}
	s.fields(cols)
}
func snapshotSources(ctx context.Context, root string) ([]SemanticSource, error) {
	inv, err := inventory.Installed(ctx, root, "", "", "")
	if err != nil {
		return nil, err
	}
	if len(inv.Problems) > 0 {
		return nil, fail("invalid_store", "cannot inventory every snapshot. Inspect store diagnostics")
	}
	var out []SemanticSource
	for _, v := range inv.Items {
		m := v.Snapshot.Source
		if m.Input.Synthetic {
			continue
		}
		s := SemanticSource{Reference: Reference{Dataset: m.DatasetID, Title: m.Input.File, Publisher: m.Publisher, PublisherField: "manifest", URL: m.Input.URL, Date: m.AccessDate}, SHA: m.Input.SHA256, SnapshotID: v.Snapshot.ID, City: v.City, Month: m.DeclaredMonth, Availability: "manifest", Measures: nativeMeasures(m)}
		if m.Profile != nil {
			s.Title = m.Profile.Title
		}
		if len(s.Measures) == 0 && m.Profile != nil {
			s.names(m.Profile.Columns)
		}
		if len(s.Measures) == 0 && m.Measurement != "" {
			s.Measures = []Measure{{ID: "source_record", Label: m.Measurement, Method: m.Parser, Role: "record", Basis: "metadata"}}
		}
		out = append(out, s)
	}
	return out, nil
}

// Publish an attribution only when host, identifier and capture day agree.
// Multiple editions in a store never silently overwrite conflicting labels.
func directorySources(ctx context.Context, root string, q Scope) ([]SemanticSource, error) {
	var out []SemanticSource
	byID := map[[3]string]Reference{}
	documents := map[[3]string]*SourceDocumentation{}
	revisions := map[[3]string]sourcedir.Row{}
	n := 0
	for _, id := range q.Directories {
		rows, receipt, err := sourcedir.Entries(ctx, root, id)
		if err != nil {
			return nil, err
		}
		n += len(rows)
		if n > maxSources {
			return nil, fail("budget_exceeded", "at most 10000 directory entries per request")
		}
		for _, r := range rows {
			x := Reference{DirectoryID: id, Portal: r.Portal, Dataset: r.ID, Title: r.Title, URL: receipt.URL, Date: receipt.AccessDate, Publisher: r.Publisher, PublisherField: r.PublisherField}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			doc := describeDocument(id, receipt, r)
			if q.Origin == "directory" {
				out = append(out, SemanticSource{Reference: x, Availability: "metadata_only", Documentation: doc, Edition: edition(r, "")})
				continue
			}
			key := [3]string{r.Portal, r.ID, receipt.AccessDate}
			if prev, ok := documents[key]; ok {
				if prev.Record != doc.Record {
					documents[key] = &SourceDocumentation{Status: "conflict"}
				}
			} else {
				documents[key] = doc
				revisions[key] = sourcedir.Row{Revisions: r.Revisions, Records: r.Records, Resources: r.Resources}
			}
			if x.Publisher == "" {
				continue
			}
			if prev, ok := byID[key]; ok {
				if publisherKey(prev.Publisher) != publisherKey(x.Publisher) {
					byID[key] = Reference{PublisherField: "conflict"}
				}
			} else {
				byID[key] = x
			}
		}
	}
	if q.Origin == "directory" {
		return out, nil
	}
	idx, err := portalcatalog.ReadIndex(root, q.CatalogID)
	if err != nil {
		return nil, err
	}
	if len(idx.Entries) > maxSources || idx.Stats.Columns > maxFields {
		return nil, fail("budget_exceeded", "catalog exceeds semantic inventory limits")
	}
	n = 0
	for _, r := range idx.Entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := SemanticSource{Reference: Reference{Portal: r.Portal, Dataset: r.DatasetID, Title: r.Title, URL: r.URL, Date: r.AccessDate}, Availability: r.Status, CaptureID: r.CaptureID, SnapshotID: r.SnapshotID, TableID: r.TableID}
		if u, err := url.Parse(r.URL); err == nil && u.Scheme == "https" && u.User == nil {
			key := [3]string{strings.ToLower(u.Host), r.DatasetID, r.AccessDate}
			ref := byID[key]
			s.Documentation = documents[key]
			if s.Documentation != nil && s.Documentation.Status != "conflict" {
				s.Edition = edition(revisions[key], r.ResourceID)
			}
			s.Publisher, s.PublisherField, s.DirectoryID = ref.Publisher, ref.PublisherField, ref.DirectoryID
		}
		s.indexed = &r
		if r.Profile != nil {
			n += len(r.Profile.Columns)
			if n > maxFields {
				return nil, fail("budget_exceeded", "too many catalog fields")
			}
			s.Grain = r.Profile.Grain
			s.fields(r.Profile.Columns)
		}
		out = append(out, s)
	}
	return out, nil
}

func localIDs(root, folder, suffix string, bound int) ([]string, error) {
	dir := filepath.Join(root, folder)
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, fail("invalid_store", "expected a local directory")
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, fail("invalid_store", "cannot open local directory")
	}
	defer f.Close()
	list, err := f.ReadDir(bound + 1)
	if err != nil && err != io.EOF || len(list) > bound {
		return nil, fail("budget_exceeded", "use a smaller collection")
	}
	var ids []string
	for _, entry := range list {
		id, ok := strings.CutSuffix(entry.Name(), suffix)
		if ok && snapshot.DigestPattern.MatchString(id) {
			if entry.Type()&os.ModeSymlink != 0 {
				return nil, fail("invalid_store", "invalid local entry")
			}
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}
func charge(path string, remaining *int64) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fail("invalid_store", "expected a regular file")
	}
	*remaining -= info.Size()
	if *remaining < 0 {
		return fail("budget_exceeded", "select a single table or use a smaller store")
	}
	return nil
}
func tableSources(ctx context.Context, root, only string) ([]SemanticSource, error) {
	ids := []string{only}
	if only == "" {
		var err error
		ids, err = localIDs(root, tables.TableDir, "", 4096)
		if err != nil {
			return nil, err
		}
	}
	var out []SemanticSource
	bytes := int64(512 << 20)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := tables.ReadPin(root, id)
		if err != nil {
			return nil, err
		}
		s := SemanticSource{Reference: Reference{Dataset: p.DatasetID, URL: p.URL, Date: p.AccessDate}, TableID: id, Availability: "local_pin", SHA: p.SHA256}
		if len(p.Columns) > 0 && only == "" {
			s.names(p.Columns)
		} else {
			if err := charge(filepath.Join(root, tables.TableDir, id, "source"), &bytes); err != nil {
				return nil, err
			}
			if p.Streamable() {
				_, err = tables.Scan(ctx, root, id, nil, func(fields, row []string) error {
					if len(s.Measures) == 0 {
						s.names(slices.Clone(fields))
					}
					return nil
				})
				if err != nil {
					return nil, err
				}
			} else {
				_, b, err := tables.Materialize(root, id)
				if err != nil {
					return nil, err
				}
				v, err := portals.LocalTable(b, p.Format, p.Columns)
				if err != nil {
					return nil, err
				}
				names := map[string]bool{}
				for _, row := range v.Rows {
					for k := range row {
						names[k] = true
					}
				}
				var cols []string
				for k := range names {
					cols = append(cols, k)
				}
				slices.Sort(cols)
				s.names(cols)
			}
			s.Availability = "verified_table"
		}
		out = append(out, s)
	}
	return out, nil
}
func captureSources(ctx context.Context, root string) ([]SemanticSource, error) {
	ids, err := localIDs(root, "portal-pages", ".json", 512)
	if err != nil {
		return nil, err
	}
	var out []SemanticSource
	bytes := int64(64 << 20)
	for _, id := range ids {
		if err := charge(filepath.Join(root, "portal-pages", id+".json"), &bytes); err != nil {
			return nil, err
		}
		v, err := portals.Replay(ctx, root, portals.Lookup{ID: id})
		if err != nil {
			return nil, err
		}
		if len(v.Datasets) != 1 {
			return nil, fail("invalid_store", "expected one dataset per capture")
		}
		d := v.Datasets[0]
		s := SemanticSource{Reference: Reference{Portal: v.Portal, Dataset: d.ID, Title: d.Title, URL: d.URL}, Availability: "verified_capture", CaptureID: id}
		if len(v.Sources) > 0 {
			s.Date = v.Sources[0].AccessDate
			if s.URL == "" {
				s.URL = v.Sources[0].URL
			}
		}
		// Only adapter-defined organizational fields. Some CKAN portals put
		// subject classifications in their organization slot.
		if slices.Contains([]string{"idescat", "ine", "miteco", "ree", "sepe", "diba"}, v.Portal) && d.Publisher != "" {
			s.Publisher, s.PublisherField = d.Publisher, "adapter"
		}
		profile, err := portalcatalog.Profile(v)
		if err != nil {
			return nil, err
		}
		s.fields(profile.Columns)
		s.Grain = profile.Grain
		if v.Mode == "jsonstat_cells" {
			describeCube(&s, v)
		}
		out = append(out, s)
	}
	return out, nil
}
func transitSources(root string) ([]SemanticSource, error) {
	reg, err := rail.List(root, struct{}{})
	if err != nil {
		return nil, err
	}
	var out []SemanticSource
	for _, src := range reg.Sources {
		v := SemanticSource{Reference: Reference{Portal: src.Portal, Dataset: src.DatasetID, Title: src.Service + " GTFS", SourceKey: src.Key, URL: src.URL}, Availability: "registered",
			Measures: []Measure{{ID: "scheduled_arrival", Field: "arrival_time", Grain: "stop_time", Label: "Scheduled arrival in service-day clock", Quality: "Can exceed 24 hours. Not a realtime observation.", Role: "time", Basis: "adapter"}, {ID: "scheduled_departure", Field: "departure_time", Grain: "stop_time", Label: "Scheduled departure in service-day clock", Role: "time", Basis: "adapter"}}}
		start := len(out)
		for _, ed := range reg.Editions {
			if ed.Source.Key == src.Key {
				s := v
				s.Date = strings.SplitN(ed.FetchedAt, "T", 2)[0]
				s.ScheduleID = ed.ID
				s.SHA = ed.SHA256
				s.Availability = "schedule_receipt"
				out = append(out, s)
			}
		}
		if len(out) == start {
			out = append(out, v)
		}
	}
	rt, err := portals.ListRT(root, struct{}{})
	if err != nil {
		return nil, err
	}
	for _, f := range rt.Feeds {
		m := Measure{ID: f.Kind, Label: f.Kind, Grain: "feed_entity", Role: "record", Basis: "adapter", Quality: "Realtime feed, not a complete trip or measured journey."}
		out = append(out, SemanticSource{Reference: Reference{Portal: f.Portal, Dataset: f.DatasetID, Title: f.Service + " " + f.Kind}, Availability: "registered", Measures: []Measure{m}})
	}
	return out, nil
}
