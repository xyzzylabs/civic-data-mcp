package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestInventoryDenominators(t *testing.T) {
	// Two publishers can use the same local ID. An older Socrata slice is
	// replaced, and each portal ID can be backed by several independent paths.
	census := []portals.Seed{
		{Portal: "generalitat", DatasetID: "older", Route: "socrata"},
		{Portal: "barcelona", DatasetID: "same", Route: "json"},
		{Portal: "aoc", DatasetID: "same", Route: "csv"},
		{Portal: "girona", DatasetID: "shapes", Route: "metadata"},
		{Portal: "idescat", DatasetID: "pmh/446/477", Route: "select_territory"},
	}
	empty := portals.Attempt{Code: "empty", CaptureID: "empty-page", URLs: []string{"https://example.org/empty"}, CheckedAt: "first"}
	failed := portals.Attempt{Code: "fetch_failed", URLs: []string{"https://example.org/failure"}, CheckedAt: "second", Detail: "publisher response: Internal Server Error"}
	entries := []portalcatalog.Entry{
		{Portal: "generalitat", DatasetID: "new", Status: "sampled", Rows: 2, Attempts: []portals.Attempt{{Code: "sampled"}}},
		{Portal: "barcelona", DatasetID: "same", Status: "blocked", Attempts: []portals.Attempt{{Code: "not_found"}, failed}},
		{Portal: "aoc", DatasetID: "same", Status: "empty", CaptureID: empty.CaptureID, Attempts: []portals.Attempt{empty, failed}},
	}
	v, err := reconcile(census, entries)
	if err != nil {
		t.Fatal(err)
	}
	v.get(key{"barcelona", "same"}).Snapshots = []string{"first-release", "second-release"}
	v.get(pageKey(portals.Request{Portal: "idescat", DatasetID: "pmh/446/477/mun"})).Pages = []string{"one", "two"}
	v.get(key{"nasa", "power-hourly"}).Reviewed = true
	r := v.finish()
	n := r.Totals
	if n.Known != 6 || n.Catalogued != 5 || n.Probed != 3 || n.Sampled != 1 || n.Empty != 1 || n.Blocked != 1 ||
		n.Metadata != 1 || n.Territory != 1 || n.WithRows != 3 || n.WithoutRows != 3 || n.WithoutValid != 2 ||
		n.External != 1 || n.Reviewed != 1 || len(r.WithRows) != 3 || len(r.WithoutRows) != 3 {
		t.Fatal(n)
	}
	if len(r.Empty) != 1 || r.Empty[0].DataURL != empty.URLs[0] || r.Empty[0].LastCode != failed.Code || r.Empty[0].CheckedAt != empty.CheckedAt ||
		r.Empty[0].OtherRows || len(r.Blocked) != 1 || !r.Blocked[0].OtherRows || r.Blocked[0].Attempts != 2 ||
		r.ByPortal["barcelona"].BlockedCodes["fetch_failed"] != 1 || !strings.Contains(r.Blocked[0].Reason, "500") {
		t.Fatal(r.Empty, r.Blocked)
	}
	if r.ByPortal["idescat"].WithRows != 1 || r.ByPortal["generalitat"].Known != 1 || r.ByPortal["aoc"].WithRows != 0 {
		t.Fatal("mixed publisher scopes or counted a territory twice")
	}
	if _, err := reconcile(append(census, census[1]), entries); err == nil {
		t.Fatal("duplicate census identity")
	}
	if _, err := reconcile(census, append(entries, entries[0])); err == nil {
		t.Fatal("duplicate scan identity")
	}
}

func TestUpstreamNormalization(t *testing.T) {
	for _, tc := range []struct {
		id, url string
		want    key
	}{
		{"school-view", "https://analisi.transparenciacatalunya.cat/resource/kvmv-ahh4.json?year=2025", key{"generalitat", "kvmv-ahh4"}},
		{"other", "https://analisi.transparenciacatalunya.cat/api/views/kvmv-ahh4", key{"generalitat", "kvmv-ahh4"}},
		{"city-weather", "https://power.larc.nasa.gov/api/temporal/hourly/point?x=3", key{"nasa", "power-hourly"}},
		{"districts-converted-geojson", "https://opendata-ajuntament.barcelona.cat/data/districts.json", key{"barcelona", "districts"}},
		{"ship", "https://opendata.portdebarcelona.cat/data/file.csv", key{"opendata.portdebarcelona.cat", "ship"}},
	} {
		if k, err := upstream(tc.id, tc.url); err != nil || k != tc.want {
			t.Fatal(tc, k, err)
		}
	}
	for _, bad := range []string{"http://example.org/unsafe", "https://analisi.transparenciacatalunya.cat/resource/other", "https://name@example.org/file.csv"} {
		if _, err := upstream("a", bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestAuditTablesVerifiedAndPrivate(t *testing.T) {
	root := t.TempDir()
	data := []byte("name;count\nprivate-cell;1\n")
	path := filepath.Join(root, "input.csv")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(portaljoin.TablePin{DatasetID: "places", Format: "csv", URL: "https://opendata-ajuntament.barcelona.cat/data/places.csv", AccessDate: "2025-04-04", SHA256: snapshot.Hash(data)})
	if err != nil {
		t.Fatal(err)
	}
	tbl, err := portaljoin.ImportTable(root, path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	v, err := reconcile([]portals.Seed{{Portal: "barcelona", DatasetID: "places", Route: "metadata"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := v.audit(t.Context(), root); err != nil {
			t.Fatal(err)
		}
	}
	r := v.finish()
	if r.AuditTables != 1 || r.Totals.WithRows != 1 || len(r.WithRows[0].Tables) != 1 || r.WithRows[0].Tables[0] != tbl.ID {
		t.Fatal(r.AuditTables, r.Totals)
	}
	b, err := json.Marshal(r)
	if err != nil || bytes.Contains(b, []byte("private-cell")) {
		t.Fatal("row values leaked", err)
	}
	file := filepath.Join(root, "portal-tables", tbl.ID, "source")
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := v.audit(t.Context(), root); err == nil {
		t.Fatal("corrupt duplicate trusted")
	}
}

func TestPackConfigurationNeedsEvidence(t *testing.T) {
	v, err := reconcile(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.addPacks(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	r := v.finish()
	if r.PackStore || r.Pins == 0 || r.VerifiedPins != 0 || r.Totals.Reviewed == 0 || r.Totals.WithRows != 0 {
		t.Fatal("configuration counted as a snapshot")
	}
	root := t.TempDir()
	dir := filepath.Join(root, snapshot.Hash(nil))
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := v.addPacks(t.Context(), root); err == nil {
		t.Fatal("corrupt pack accepted")
	}
}

func TestCensusDigestAndDiagnostics(t *testing.T) {
	root := t.TempDir()
	census, receipt := []byte("census"), []byte("receipt")
	data := fmt.Sprintf("%s  ./input/catalog.json\n%s  ./receipt.json\n", snapshot.Hash(census), snapshot.Hash(receipt))
	if err := os.WriteFile(filepath.Join(root, "SHA256SUMS"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkManifest(root, census, receipt); err != nil {
		t.Fatal(err)
	}
	if err := checkManifest(root, []byte("other"), receipt); err == nil {
		t.Fatal("edited census accepted")
	}
	reason := diagnosis(portalcatalog.Entry{Status: "blocked", Attempts: []portals.Attempt{{URLs: []string{"https://example.org"}, Code: "schema_changed", Detail: "unexpected raw cell"}}})
	if reason.Reason != "schema_changed" {
		t.Fatal("unexpected diagnostic escaped the journal")
	}
	var out bytes.Buffer
	if err := run(t.Context(), nil, &out); err == nil || out.Len() != 0 {
		t.Fatal("accepted missing audit")
	}
}
