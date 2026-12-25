package explore

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

type registry map[string]module.Tool

func library(t *testing.T) []regions.Pack {
	t.Helper()
	b, err := os.ReadFile("../packs/barcelona.json")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := regions.DecodeAll([][]byte{b})
	if err != nil {
		t.Fatal(err)
	}
	return lib
}
func registered(packs []regions.Pack, cfg *inventory.Configuration, browse *module.Tool) registry {
	r := registry{}
	for _, tool := range Tools(packs, cfg, browse) {
		r[tool.Name] = tool
	}
	return r
}
func (r registry) call(t *testing.T, root, tool, request string) any {
	t.Helper()
	v, err := r[tool].Run(root, []byte(request))
	if err != nil {
		t.Fatalf("%s %s: %v", tool, request, err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	if err = json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	schema, err := r[tool].Output.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(result); err != nil {
		t.Fatalf("%s invalid output: %v", tool, err)
	}
	return v
}
func (r registry) reject(t *testing.T, root, tool, request, code string) {
	t.Helper()
	_, err := r[tool].Run(root, []byte(request))
	if err == nil || code != "" && inventory.CodeOf(err) != code {
		t.Fatalf("%s %s: expected %q, got %v", tool, request, code, err)
	}
}

func TestPackSearchAndCompanions(t *testing.T) {
	root := t.TempDir()
	r := registered(library(t), nil, nil)
	first := r.call(t, root, "search", `{"query":"BÍCING","month":"2025-04","city":"Barcelona","limit":1}`).(Page)
	second := r.call(t, root, "search", `{"query":"bicing","month":"2025-04","city":"barcelona","limit":1,"offset":1}`).(Page)
	if first.Total != 2 || first.Next == nil || *first.Next != 1 || second.Next != nil || first.Matches[0].SourceKey == second.Matches[0].SourceKey {
		t.Fatal(first, second)
	}
	for _, v := range []Hit{first.Matches[0], second.Matches[0]} {
		if v.Category != "mobility" || v.Month != "2025-04" || v.Status != "metadata_only" || v.SnapshotID != "" {
			t.Fatal(v)
		}
	}
	counts := r.call(t, root, "list_categories", `{"origin":"pack"}`).(CategoryPage)
	if counts.PackReleases != len(library(t)[0].Sources) || counts.PackSeries < 1 || counts.Total != counts.PackReleases+counts.PackSeries {
		t.Fatal(counts)
	}
	meta := r.call(t, root, "search", `{"query":"MITMS"}`).(Page)
	if meta.Total != 1 || meta.Matches[0].SourceKey != "" || meta.Matches[0].Status != "metadata_only" || meta.Matches[0].Category != "mobility" {
		t.Fatal(meta)
	}
	noPack := registered(nil, nil, nil)
	if v := noPack.call(t, root, "search", `{"query":"bicing"}`).(Page); v.Total != 0 {
		t.Fatal(v)
	}
	related := r.call(t, root, "related_datasets", `{"source_key":"bicing-status-2025-04","limit":1}`).(Page)
	if related.Matches[0].SourceKey != "bicing-info-2025-04" || !slices.Contains(related.Matches[0].Reasons, "companion_dataset") || related.Matches[0].Compatibility != nil {
		t.Fatal(related)
	}
	preview := r.call(t, root, "preview_dataset", `{"source_key":"bicing-info-2025-04"}`).(Preview)
	if preview.Available != nil || preview.Source.Status != "metadata_only" {
		t.Fatal(preview)
	}
	rec := r.call(t, root, "recommend_sources", `{"question":"Bicing and noise"}`).(Page)
	seen := map[string]bool{}
	for _, h := range rec.Matches {
		if seen[h.DatasetID] || len(h.Reasons) == 0 {
			t.Fatal(h)
		}
		seen[h.DatasetID] = true
	}
	if len(seen) < 2 {
		t.Fatal(rec)
	}
	for _, q := range []string{`{"month":"2025-00"}`, `{"month":"2025-01","edition_year":"2025"}`, `{"limit":0}`, `{"offset":-1}`, `{"query":" "}`, `{"category":"invalid"}`} {
		r.reject(t, root, "search", q, "invalid_request")
	}
	for _, q := range []string{`{}`, `{"question":"and the"}`, `{"query":"noise","question":"bicing"}`} {
		r.reject(t, root, "recommend_sources", q, "invalid_request")
	}
	for _, q := range []string{`{}`, `{"source_key":"noise","columns":[]}`, `{"source_key":"noise","columns":["s","s"]}`, `{"source_key":"noise","limit":11}`, `{"source_key":"noise","snapshot_id":"` + snapshot.Hash(nil) + `"}`} {
		r.reject(t, root, "preview_dataset", q, "invalid_request")
	}
}

func TestUnifiedSearchAndVisibleTable(t *testing.T) {
	root := t.TempDir()
	r := registered(library(t), nil, nil)
	data := []byte("hour,noise,private\n05,45.4,hidden\n06,47.9,hidden\n")
	file := filepath.Join(root, "input.csv")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	pin := tables.TablePin{DatasetID: "noise-sample", URL: "https://example.org/noise", AccessDate: "2025-01-01", SHA256: snapshot.Hash(data), Format: "csv", Columns: []string{"hour", "noise"}}
	b, _ := json.Marshal(pin)
	info, err := tables.ImportTable(root, file, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := portalcatalog.Install(root, portalcatalog.Assemble([]portalcatalog.Entry{{Portal: "generalitat", Title: "Noise exposure", DatasetID: "abcd-1234", Status: "blocked"}}))
	if err != nil {
		t.Fatal(err)
	}
	all := r.call(t, root, "search", `{"query":"noise","limit":20}`).(Page)
	origins := map[string]bool{}
	for _, hit := range all.Matches {
		origins[hit.Origin] = true
	}
	if !origins["table"] || !origins["catalog"] || !origins["pack"] || all.CatalogID != receipt.CatalogID {
		t.Fatal(all)
	}
	cats := r.call(t, root, "list_categories", `{"category":"noise"}`).(CategoryPage)
	if len(cats.Categories) != 1 || cats.Categories[0].Origins["table"] != 1 || cats.Categories[0].Portals["generalitat"] != 1 {
		t.Fatal(cats)
	}
	v := r.call(t, root, "preview_dataset", `{"table_id":"`+info.ID+`","columns":["hour"],"limit":1}`).(Preview)
	if v.Available == nil || *v.Available != 2 || len(v.Rows) != 1 || len(v.Rows[0]) != 1 || v.Rows[0]["hour"] != "05" || v.SHA256 != pin.SHA256 {
		t.Fatal(v)
	}
	r.reject(t, root, "preview_dataset", `{"table_id":"`+info.ID+`","columns":["private"]}`, "invalid_request")
	if _, err := portalcatalog.Install(root, portalcatalog.Assemble(nil)); err != nil {
		t.Fatal(err)
	}
	r.reject(t, root, "search", `{}`, "ambiguous_catalog")
	if p := r.call(t, root, "search", `{"origin":"catalog","catalog_id":"`+receipt.CatalogID+`"}`).(Page); p.Total != 1 {
		t.Fatal(p)
	}
	src := filepath.Join(root, tables.TableDir, info.ID, "source")
	if err := os.Chmod(src, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, bytes.Replace(data, []byte("47.9"), []byte("13.9"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	r.reject(t, root, "preview_dataset", `{"table_id":"`+info.ID+`","limit":1}`, "digest_mismatch")
}

func TestExplicitLiveOnly(t *testing.T) {
	root := t.TempDir()
	var calls []string
	browse := module.Tool{Name: "browse_portal", RunContext: func(ctx context.Context, s string, raw []byte) (any, error) {
		var q portals.Request
		if json.Unmarshal(raw, &q) != nil || q.Query != "bicing" || q.Limit != 20 || s != root || q.DatasetID != "" {
			t.Fatalf("unexpected request %s", raw)
		}
		calls = append(calls, q.Portal)
		if q.Portal == "aoc" {
			return nil, fail("unavailable", "untrusted diagnostics")
		}
		return portals.Result{Portal: q.Portal, More: true, Datasets: []portals.Dataset{{ID: "bcn", Title: "Publisher hit"}}}, nil
	}}
	cfg := &inventory.Configuration{}
	r := registered(library(t), cfg, &browse)
	q := `{"query":"bicing","live_portals":["aoc","barcelona"]}`
	r.reject(t, root, "search", q, "online_required")
	cfg.Online = true
	r.reject(t, root, "search", q, "online_required")
	cfg.Tools = []string{"browse_portal"}
	registered(nil, cfg, nil).reject(t, root, "search", q, "online_required")
	for _, bad := range []string{`{"live_portals":["aoc"]}`, `{"query":"x","live_portals":["aoc","aoc"]}`, `{"query":"x","live_portals":["private"]}`, `{"query":"x","live_portals":["aoc","barcelona","generalitat","reus"]}`, `{"query":"x","city":"reus","live_portals":["reus"]}`} {
		r.reject(t, root, "search", bad, "invalid_request")
	}
	offline := r.call(t, root, "search", `{"query":"bicing"}`).(Page)
	if len(calls) != 0 {
		t.Fatal(calls)
	}
	page := r.call(t, root, "search", q).(Page)
	if page.Total != offline.Total+1 || len(page.Live) != 2 || page.Live[0].Error != "unavailable" || !page.Live[1].More || !slices.Equal(calls, []string{"aoc", "barcelona"}) {
		t.Fatal(calls, page)
	}
}

func TestStructuralCompatibilityNeedsExplicitRadiusAndSavedBytes(t *testing.T) {
	root := t.TempDir()
	r := registered(nil, nil, nil)
	var entries []portalcatalog.Entry
	for _, id := range []string{"left", "right"} {
		profile, err := portalcatalog.Profile(portals.Result{Portal: "barcelona", Datasets: []portals.Dataset{{ID: id}}, Rows: []map[string]any{{"year": "2024", "lat": 41.2, "lon": 2.1}}})
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, portalcatalog.Entry{Portal: "barcelona", DatasetID: id, Status: "sampled", CaptureID: snapshot.Hash([]byte(id)), Profile: &profile})
	}
	if _, err := portalcatalog.Install(root, portalcatalog.Assemble(entries)); err != nil {
		t.Fatal(err)
	}
	start := `{"capture_id":"` + entries[0].CaptureID + `","verify_matches":true`
	page := r.call(t, root, "related_datasets", start+"}").(Page)
	if page.Total != 1 || page.Matches[0].Compatibility == nil {
		t.Fatal(page)
	}
	c := page.Matches[0].Compatibility
	if c.Status != "structural" || c.Mode != "space_time" || !c.NeedsRadius || c.Pairs != nil {
		t.Fatal(c)
	}
	r.reject(t, root, "related_datasets", start+`,"pair_radius_m":100}`, "")
	if v := r.call(t, root, "search", `{"query":"year"}`).(Page); v.Total != 2 {
		t.Fatal(v)
	}
}
func TestNativePreviewIntegrityAndSyntheticScope(t *testing.T) {
	root := t.TempDir()
	data := []byte("idTram,data,estatActual,estatPrevist\n001,20240401000000,0,1\n002,20240430235959,6,0\n")
	pin := snapshot.Pin{File: "2024_04_Abril_TRAMS_TRAMS.csv", Synthetic: true, SHA256: snapshot.Hash(data)}
	file := filepath.Join(t.TempDir(), pin.File)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := snapshot.ImportPinned(root, file, "2024-04", regions.Native(pin.File, false, false), pin, "2025-01-01")
	if err != nil {
		t.Fatal(err)
	}
	r := registered(nil, nil, nil)
	// A fixture may be inspected by explicit ID, but must never enter the
	// public discovery results just because it has the same filename.
	if hits := r.call(t, root, "search", `{"origin":"snapshot"}`).(Page); hits.Total != 0 {
		t.Fatal(hits)
	}
	q := `{"snapshot_id":"` + s.ID + `","columns":["idTram","estatActual"],"limit":1}`
	v := r.call(t, root, "preview_dataset", q).(Preview)
	if v.Source.Status != "synthetic_fixture" || v.Available == nil || *v.Available != 2 || len(v.Rows) != 1 || v.Rows[0]["idTram"] != "001" || v.Rows[0]["estatActual"] != "0" || len(v.Rows[0]) != 2 {
		t.Fatal(v)
	}
	manifest := filepath.Join(root, s.ID, "manifest.json")
	if err := os.Chmod(manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	r.reject(t, root, "preview_dataset", q, "digest_mismatch")
}

func TestSparsePreviewPreservesMissingAndNull(t *testing.T) {
	rows := []map[string]any{{"name": "x"}, {"name": "y", "value": nil}, {"name": "z", "value": 0}}
	var v Preview
	if err := v.project(rows, PreviewRequest{Limit: 2, Columns: []string{"value"}}); err != nil {
		t.Fatal(err)
	}
	if len(v.Rows) != 2 || len(v.Rows[0]) != 0 || len(v.Rows[1]) != 1 || v.Rows[1]["value"] != nil || v.Available == nil || *v.Available != 3 {
		t.Fatal(v)
	}
	if err := v.project(rows, PreviewRequest{Limit: 1, Columns: []string{"not_present"}}); err == nil {
		t.Fatal("unknown column was accepted")
	}
}
