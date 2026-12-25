package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestAnalysisFlags(t *testing.T) {
	parse := func(args string) (analysisOptions, error) {
		f := flag.NewFlagSet("expand", flag.ContinueOnError)
		f.Bool("online", false, "")
		f.String("dataset", "", "")
		f.Int("limit", 500, "")
		var a analysisOptions
		a.flags(f)
		if err := f.Parse(strings.Fields(args)); err != nil {
			t.Fatal(err)
		}
		return a, a.validate(f)
	}
	const valid = "-analyze journal -boundaries ids"
	a, err := parse(valid)
	if err != nil || a.timezone != "Europe/Madrid" || a.radius != 1000 || a.grain != "" {
		t.Fatal(a, err)
	}
	for _, args := range []string{"", "-online -dataset one -limit 50", valid + " -timezone UTC -radius 250 -grain year"} {
		if _, err := parse(args); err != nil {
			t.Fatal(args, err)
		}
	}
	for _, args := range []string{"-analyze journal", "-boundaries ids", "-timezone UTC", valid + " -online",
		valid + " -dataset one", valid + " -limit 50", valid + " -radius NaN", valid + " -radius 0",
		valid + " -radius 10001", valid + " -timezone Local", valid + " -grain minute"} {
		if _, err := parse(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
}

func cohortSample(t *testing.T, root, catalog, id string) (portalcatalog.Entry, observation) {
	t.Helper()
	const host = "analisi.transparenciacatalunya.cat"
	const base = "https://" + host
	const date = "2025-05-01"
	e := portalcatalog.Entry{Portal: "generalitat", Route: "socrata", SampleMode: "socrata", DatasetID: id, CaptureID: snapshot.Hash([]byte(id)),
		Profile: &portalcatalog.Fields{
			Space: portaljoin.Axis{Selected: &portaljoin.Candidate{Fields: []string{"lat", "long"}}},
			Time:  portaljoin.Axis{Selected: &portaljoin.Candidate{Fields: []string{"dia"}}},
		}}
	q := projection(e, 500)
	meta := []byte(fmt.Sprintf(`{"assetType":"dataset","id":%q,"name":"Rain","columns":[{"fieldName":"lat","dataTypeName":"Number"},{"fieldName":"long","dataTypeName":"Number"},{"fieldName":"dia","dataTypeName":"Calendar date"}]}`, id))
	s := portals.Seed{Portal: e.Portal, DatasetID: id, Route: e.Route, Options: []portals.Request{q}, Metadata: meta,
		MetadataSource: portals.Source{URL: base + "/api/catalog/v1?domains=" + host + "&only=datasets&limit=500&offset=0&order=dataset_id",
			AccessDate: date, Bytes: len(meta), SHA256: snapshot.Hash(meta)}}
	body := []byte(`[{"lat":"41.4","long":"2.1","dia":"2025-04-04"}]`)
	src := portals.Source{URL: base + "/resource/" + id + ".json?%24limit=501&%24offset=0&%24order=%3Aid&%24select=lat%2Clong%2Cdia",
		AccessDate: date, SHA256: snapshot.Hash(body), Bytes: len(body)}
	page, err := portals.ReplayExpanded(t.Context(), s, q, src, body)
	if err != nil {
		t.Fatal(err)
	}
	sampleID, err := portals.SaveSample(t.Context(), root, s, page, body)
	if err != nil {
		t.Fatal(err)
	}
	e.Attempts = []portals.Attempt{{CaptureID: e.CaptureID, Code: "sampled", Sources: page.Sources}}
	return e, observation{CatalogID: catalog, CaptureID: e.CaptureID, SampleID: sampleID, Source: &src,
		Request: q, CheckedAt: date + "T12:00:00Z", Rows: 1}
}

func TestAnalyzeOffline(t *testing.T) {
	root := t.TempDir()
	write := func(name string, b []byte) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	b := []byte("codimuni;nommuni;the_geom\n" + `080018;Test;"SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))"`)
	pin, err := json.Marshal(portaljoin.TablePin{DatasetID: "towns", Format: "csv", URL: "https://example.org/towns.csv", AccessDate: "2025-05-01", SHA256: snapshot.Hash(b)})
	if err != nil {
		t.Fatal(err)
	}
	info, err := portaljoin.ImportTable(root, write("towns.csv", b), bytes.NewReader(pin))
	if err != nil {
		t.Fatal(err)
	}
	catalog := snapshot.Hash([]byte("catalog"))
	var entries []portalcatalog.Entry
	var obs []observation
	for _, id := range []string{"aaaa-1111", "bbbb-2222", "cccc-3333"} {
		e, o := cohortSample(t, root, catalog, id)
		entries, obs = append(entries, e), append(obs, o)
	}
	var journal bytes.Buffer
	for _, o := range slices.Backward(obs) {
		if err := json.NewEncoder(&journal).Encode(o); err != nil {
			t.Fatal(err)
		}
	}
	a := analysisOptions{journal: write("journal.ndjson", journal.Bytes()), boundaries: write("boundaries.json", []byte(fmt.Sprintf("[%q]", info.ID))),
		timezone: "Europe/Madrid", radius: 1000}
	for _, grain := range []string{"", "year"} {
		a.grain = grain
		var out bytes.Buffer
		if err := a.run(t.Context(), root, catalog, entries, &out); err != nil {
			t.Fatal(err)
		}
		var report analysisReport
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
		if report.CatalogID != catalog || !slices.Equal(report.TerritoryTableIDs, []string{info.ID}) ||
			report.Grain != a.grain || report.Timezone != a.timezone || report.PairRadiusM != a.radius ||
			len(report.Coverage) != 3 || len(report.Pairs) != 3 {
			t.Fatal("inconsistent cohort report")
		}
		for i, c := range report.Coverage {
			if c.Scope.SampleID != obs[i].SampleID || c.EligibleRows != 1 || c.Status != "ready" {
				t.Fatal(c)
			}
		}
		want := "day"
		if grain != "" {
			want = grain
		}
		for i, pair := range [][2]int{{0, 1}, {0, 2}, {1, 2}} {
			p := report.Pairs[i]
			if p.LeftSampleID != obs[pair[0]].SampleID || p.RightSampleID != obs[pair[1]].SampleID ||
				p.Grain != want || !p.Verified || p.Best == nil || p.Best.TerritoryCode != "080018" ||
				p.Best.TotalPairs != 1 || p.Best.Join.PairRadiusM != a.radius {
				t.Fatal(p)
			}
		}
	}
	// The receipt is well-formed but no longer identifies the saved response.
	for _, changed := range [][]byte{
		bytes.Replace(journal.Bytes(), []byte(obs[0].Source.SHA256), []byte(snapshot.Hash(nil)), 1),
		bytes.Replace(journal.Bytes(), []byte("/resource/"), []byte("/altered/"), 1),
		bytes.Replace(journal.Bytes(), []byte(`"rows":1`), []byte(`"rows":2`), 1),
	} {
		write("journal.ndjson", changed)
		var out bytes.Buffer
		if err := a.run(t.Context(), root, catalog, entries, &out); err == nil || out.Len() != 0 {
			t.Fatal("analyzed a journal inconsistent with the saved sample")
		}
	}
	write("journal.ndjson", journal.Bytes())
	entries[0].Attempts[0].Sources[0].SHA256 = snapshot.Hash(nil)
	var out bytes.Buffer
	if err := a.run(t.Context(), root, catalog, entries, &out); err == nil || out.Len() != 0 {
		t.Fatal("accepted a different catalogue metadata receipt")
	}
}

func TestObservationValidation(t *testing.T) {
	catalog := snapshot.Hash([]byte("catalog"))
	e, o := cohortSample(t, t.TempDir(), catalog, "aaaa-1111")
	read := func(b []byte) ([]observation, error) {
		return readObservations(bytes.NewReader(b), catalog, []portalcatalog.Entry{e})
	}
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := read(b); err != nil || !reflect.DeepEqual(v, []observation{o}) {
		t.Fatal(v, err)
	}
	for _, bad := range [][]byte{nil, bytes.Join([][]byte{b, b}, []byte("\n")), append(b, 'x'),
		bytes.Replace(b, []byte(`"rows":1`), []byte(`"rows":2,"rows":1`), 1),
		bytes.Replace(b, []byte(`"rows":1`), []byte(`"rows":1,"extra":true`), 1)} {
		if _, err := read(bad); err == nil {
			t.Fatal("accepted missing, duplicate or malformed observations")
		}
	}
	for i, change := range []func(*observation){
		func(o *observation) { o.CatalogID = snapshot.Hash(nil) },
		func(o *observation) { o.CaptureID = snapshot.Hash(nil) },
		func(o *observation) { o.SampleID = "" },
		func(o *observation) { o.Source = nil },
		func(o *observation) { o.Source.AccessDate = "2025-04-01" },
		func(o *observation) { o.Source.URL = "http://example.org" },
		func(o *observation) { o.Source.SHA256 = "bad" },
		func(o *observation) { o.Source.Bytes = 0 },
		func(o *observation) { o.CheckedAt = "2025-05-01" },
		func(o *observation) { o.More = true },
		func(o *observation) { o.Rows = 0 },
		func(o *observation) { o.Error = "failed" },
		func(o *observation) { o.Request.Columns[0] = "other" },
		func(o *observation) { o.Request.Offset = 1 },
		func(o *observation) { o.Request.Limit = 501 },
		func(o *observation) { o.Request.ResourceID = "another" },
	} {
		var altered observation
		if err := json.Unmarshal(b, &altered); err != nil {
			t.Fatal(err)
		}
		change(&altered)
		raw, err := json.Marshal(altered)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := read(raw); err == nil {
			t.Fatalf("accepted invalid observation %d", i)
		}
	}
}
