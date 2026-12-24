package portalcatalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestCatalogOfflineLookup(t *testing.T) {
	a := compatEntry(t, "a", portaljoin.Row{"year": 2024, "lat": 41.2, "lon": 2.1})
	b := compatEntry(t, "b", portaljoin.Row{"year": 2023, "lat": 41.3, "lon": 2.1})
	c := compatEntry(t, "c", portaljoin.Row{"year": 2025})
	d := compatEntry(t, "d", portaljoin.Row{"year": 2025, "geometry": "SRID=4326;POLYGON ((2 41,3 41,3 42,2 41))"})
	if _, ok := Compatible(a, d, "", 25); ok {
		t.Fatal("polygon cannot use an explicit radius")
	}
	if _, ok := Compatible(a, c, "", 25); ok {
		t.Fatal("radius must not silently become time only")
	}
	idx := Index{Version: format, Stats: Stats{Datasets: 4}, Entries: []Entry{a, b, c, d}}
	for i := range idx.Entries {
		e := &idx.Entries[i]
		e.Modes = Modes(*e, *e)
		e.Title = "Estació " + e.DatasetID
		e.Attempts = []portals.Attempt{{Code: "sampled", CheckedAt: "2025-01-02T00:00:00Z", CaptureID: e.CaptureID}}
	}
	store := t.TempDir()
	rec, err := Install(store, idx)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Install(store, idx)
	if err != nil || again.CatalogID != rec.CatalogID {
		t.Fatal(err, again)
	}
	q := Query{CatalogID: rec.CatalogID, Query: "estacio", WithCaptureID: a.CaptureID, Limit: 1}
	page, err := Search(t.Context(), store, q)
	if err != nil || page.Total != 3 || *page.NextOffset != 1 || !page.Datasets[0].Suggestion.NeedsRadius || page.Datasets[0].Profile != nil {
		t.Fatal(page, err)
	}
	q.Query = "lon"
	q.PairRadiusM = 20
	q.IncludeProfile = true
	got, err := Search(t.Context(), store, q)
	if err != nil || got.Total != 1 || got.Datasets[0].Suggestion.Join.PairRadiusM != 20 || got.Datasets[0].Profile == nil || got.Datasets[0].SourceCheckedAt == "" {
		t.Fatal(got, err)
	}
	q.WithCaptureID = ""
	if _, err := Search(t.Context(), store, q); err == nil {
		t.Fatal("unanchored radius")
	}
	path := filepath.Join(store, folder, rec.CatalogID+".json")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Search(t.Context(), store, Query{CatalogID: rec.CatalogID}); err == nil {
		t.Fatal("tampered catalog")
	}
	if _, err := Install(store, idx); err == nil {
		t.Fatal("overwrote a corrupt catalog")
	}
}
func TestCatalogRejectsBadJournal(t *testing.T) {
	q := portals.Request{Portal: "generalitat", DatasetID: "abcd-1234", Limit: 5}
	seeds := []portals.Seed{{Portal: q.Portal, DatasetID: q.DatasetID, Options: []portals.Request{q}}}
	a := portals.Attempt{Code: "not_found", Request: q, CheckedAt: "2026-01-01T00:00:00Z", URLs: []string{"https://example.org"}}
	buf, _ := json.Marshal(a)
	j, err := ReadAttempts(strings.NewReader(string(buf)), seeds)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string][]portals.Attempt{nil, j} {
		if _, err := Build(t.Context(), t.TempDir(), seeds, bad); err == nil {
			t.Fatal("unverified failure or missing coverage")
		}
	}
	a.Request.ResourceID = "other"
	buf, _ = json.Marshal(a)
	if _, err := ReadAttempts(strings.NewReader(string(buf)), seeds); err == nil {
		t.Fatal("unrelated resource")
	}
}
func TestCalendarDisplayType(t *testing.T) {
	p, err := Profile(portals.Result{Portal: "generalitat", Datasets: []portals.Dataset{{ID: "test", Fields: []portals.Field{{Name: "inici", Type: "Calendar date"}}}}, Rows: []portaljoin.Row{{"inici": "2025-02-01T00:00:00.000"}}})
	if err != nil || p.Grain != "day" {
		t.Fatal(p, err)
	}
}
