package indicators

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

func TestReleaseInventoryAndGuard(t *testing.T) {
	r := registered(t, "barcelona", "catalonia/girona")
	root := t.TempDir()
	p := r.call(t, root, "list_indicators", `{"source_key":"bicing-status-2025-04"}`).(Page[Definition])
	if p.Total < 3 || !p.Rows[0].Descriptive {
		t.Fatal(p)
	}
	if r.call(t, root, "list_indicators", `{"source_key":"bicing-status-2025-04","comparison_only":true}`).(Page[Definition]).Total != 0 {
		t.Fatal("unreviewed measurement authorized")
	}
	c := r.call(t, root, "compare_territories", `{"indicator":"bikes_available","baseline":{"source_key":"bicing-status-2024-04"},"comparison":{"source_key":"bicing-status-2025-04"}}`).(Comparison)
	if c.Status != "blocked" || !slices.Contains(c.Issues, "descriptive_only") || len(c.Rows) != 0 {
		t.Fatal(c)
	}
	page := r.call(t, root, "semantic_catalog", `{"source_key":"girona-power-2025-04","indicator":"temperature_c","query":"precipitation_mm"}`).(SemanticPage)
	if page.Total != 0 {
		t.Fatal("different fields satisfied the two filters")
	}
	page = r.call(t, root, "semantic_catalog", `{"source_key":"girona-power-2025-04","indicator":"temperature_c","query":"T2M"}`).(SemanticPage)
	if page.Total != 1 || page.Rows[0].Status != "contract" || page.Digest == "" {
		t.Fatal(page)
	}
}
func addDirectory(t *testing.T, root, body, date string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "source.json")
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := sourcedir.Install(t.Context(), root, file, "https://data.example.org/data.json", date, snapshot.Hash([]byte(body)), false)
	if err != nil {
		t.Fatal(err)
	}
	return d.ID
}
func TestSamePortalPublisherAndDate(t *testing.T) {
	if publisherKey("Ferrocarrils de la Generalitat de Catalunya (FGC)") != publisherKey("Ferrocarrils de la Generalitat de Catalunya") {
		t.Fatal("alias")
	}
	root := t.TempDir()
	source := `{"dataset":[{"identifier":"a","publisher":{"name":"Ajuntament de Barcelona"}},{"identifier":"b","publisher":{"name":"Ajuntament de Girona"}}]}`
	day := "2025-01-02"
	dir := addDirectory(t, root, source, day)
	stale := addDirectory(t, root, source, "2025-01-03")
	conflict := addDirectory(t, root, `{"dataset":[{"identifier":"a","publisher":{"name":"Ajuntament de Reus"}}]}`, day)
	profile := &portalcatalog.Fields{Columns: []portalcatalog.Column{{Name: "year"}, {Name: "region"}, {Name: "value"}}}
	var entries []portalcatalog.Entry
	for _, id := range []string{"a", "b", "c"} {
		entries = append(entries, portalcatalog.Entry{Portal: "town", DatasetID: id, Title: "Local totals", URL: "https://data.example.org/" + id, AccessDate: day, Profile: profile, Status: "metadata_only"})
	}
	rec, err := portalcatalog.Install(root, portalcatalog.Assemble(entries))
	if err != nil {
		t.Fatal(err)
	}
	audit := func(dirs ...string) Audit {
		t.Helper()
		a, err := library(nil).audit(t.Context(), root, AuditQuery{Scope: Scope{CatalogID: rec.CatalogID, Directories: dirs}, CrossOnly: true, Verify: true})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	fresh := audit(dir)
	if fresh.Possible != 3 || fresh.Total != 1 || fresh.Summary.Verified["unavailable"] != 1 || fresh.Coverage["unknown"] != 2 {
		t.Fatal(fresh)
	}
	pair := fresh.Rows[0]
	if pair.CrossPortal || pair.Schema != "same_fields_types_unknown" || pair.Verdict != "title_candidate" || pair.Left.PublisherField == "" {
		t.Fatal(pair)
	}
	if audit(stale).Total != 0 || audit(conflict, dir).Total != 0 || audit(dir, conflict).Inventory.PublisherConflicts != 1 {
		t.Fatal("ignored metadata conflicts or edition mismatch")
	}
	if _, err := library(nil).semantic(t.Context(), root, SemanticQuery{Scope: Scope{Directories: []string{dir, dir}}}); err == nil {
		t.Fatal("duplicate directory")
	}
	if err := os.WriteFile(filepath.Join(root, "source-directories", dir, "source.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := library(nil).semantic(t.Context(), root, SemanticQuery{Scope: Scope{Directories: []string{dir}}}); err == nil {
		t.Fatal("changed directory")
	}
}
func TestPairCoverageAndPages(t *testing.T) {
	root, r := t.TempDir(), registered(t)
	var entries []portalcatalog.Entry
	for _, k := range []string{"1", "2", "3", "4"} {
		entries = append(entries, portalcatalog.Entry{Portal: k, DatasetID: k, Title: "Road network", Status: "metadata_only"})
	}
	rec, err := portalcatalog.Install(root, portalcatalog.Assemble(entries))
	if err != nil {
		t.Fatal(err)
	}
	q := AuditQuery{Scope: Scope{CatalogID: rec.CatalogID}, Verify: true, PageRequest: PageRequest{Limit: 2}}
	seen := map[[2]string]bool{}
	for {
		raw, _ := json.Marshal(q)
		res := r.call(t, root, "audit_equivalence", string(raw)).(Audit)
		if res.Total != 6 || res.Summary.Verified["unavailable"] != 6 || res.Summary.Labels["unknown"] != 6 {
			t.Fatal(res)
		}
		for _, p := range res.Rows {
			seen[[2]string{p.Left.ID, p.Right.ID}] = true
		}
		if res.Next == nil {
			break
		}
		q.Offset = *res.Next
	}
	if len(seen) != 6 {
		t.Fatal("dropped candidate")
	}
	for _, q := range []string{`{"verify":true}`, `{"origin":"catalog"}`, `{"offset":-1}`, `{"right_id":"bad"}`, `{"origin":"directory","table_id":"x"}`, `{"sample_status":"empty_sample"}`} {
		if _, err := r["audit_equivalence"].Run(root, []byte(q)); err == nil {
			t.Fatalf("invalid %s", q)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := library(nil).audit(ctx, root, AuditQuery{}); err == nil {
		t.Fatal("ignored cancellation")
	}
}
