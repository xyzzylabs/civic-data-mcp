package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

// refreshFields starts from the previously verified key receipts. The
// five-row requests have their own cache and native capture store. Offline
// runs require both and cannot install or repair missing captures.
func (s *session) refreshFields(raw []byte, out report, dir, catalogDate string) (FieldAudit, error) {
	if dir == "" || dir != s.dir || len(out.Rows) == 0 || len(out.Rows) > 1000 {
		return FieldAudit{}, invalid
	}
	store := filepath.Join(dir, "store")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return FieldAudit{}, invalid
	}
	if st, err := os.Lstat(store); err == nil && !st.IsDir() || err != nil && !os.IsNotExist(err) {
		return FieldAudit{}, invalid
	}
	src := portals.Source{
		URL:        base + "/api/3/action/package_search?rows=1000&sort=name%20asc",
		AccessDate: catalogDate, Bytes: len(raw), SHA256: out.Catalog,
	}
	catalog, err := portals.NewDataStoreCatalog("barcelona", src, raw)
	if err != nil {
		return FieldAudit{}, invalid
	}
	a := newFieldAudit(out)
	for _, row := range out.Rows {
		if row.Level != "row_keys" {
			continue
		}
		if !catalog.Has(row.ID, row.Selected) || !slices.ContainsFunc(row.Attempts, func(x attempt) bool {
			return x.ID == row.Selected && x.Level == "row_keys" && x.Via == "datastore" && len(x.keyIDs) > 0
		}) {
			return FieldAudit{}, invalid
		}
		a.Requested++
		address := strings.Replace(dataURL(row.Selected), "fields=_id&limit=2", "limit=5", 1)
		r, b, err := s.get("fields-"+row.Selected, address, 512<<10, resource{})
		if err != nil {
			return FieldAudit{}, err
		}
		if r.Problem != "" {
			a.flag(row, "field_page_"+r.Problem)
			continue
		}
		if !r.Complete {
			a.flag(row, "incomplete_field_page")
			continue
		}
		requested, err := time.Parse(time.RFC3339Nano, r.At)
		if err != nil || requested.UTC().Format(time.DateOnly) < catalogDate {
			return FieldAudit{}, invalid
		}
		pageSource := portals.Source{URL: r.URL, AccessDate: requested.UTC().Format(time.DateOnly), Bytes: r.Bytes, SHA256: r.SHA}
		page, err := catalog.Page(context.Background(), store, row.ID, row.Selected, pageSource, b, s.client != nil)
		if err != nil {
			if e, ok := err.(*snapshot.Error); ok && (e.Code == "schema_changed" || e.Code == "budget_exceeded") {
				a.flag(row, "field_page_"+e.Code)
				continue
			}
			return FieldAudit{}, err
		}
		if len(page.Rows) == 0 {
			a.flag(row, "empty_field_page")
			continue
		}
		sample := resources.Sample{DatasetID: row.ID, ResourceID: row.Selected, CaptureID: page.CaptureID, AccessDate: pageSource.AccessDate, Rows: len(page.Rows), More: page.More}
		a.addPage(row, sample, page, r)
	}
	return a.finish(), nil
}
