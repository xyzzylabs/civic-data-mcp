package portals

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestSeedReal(t *testing.T) {
	dir := os.Getenv("CIVIC_SCAN_INPUT")
	if dir == "" {
		t.Skip("set CIVIC_SCAN_INPUT for the saved inventory")
	}
	seeds, err := LoadSeeds(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	// Compare order to an independent pass over the saved non-Socrata identities.
	var original []Seed
	if err := seedRead(filepath.Join(dir, "catalog.json"), &original); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, s := range original {
		if s.Portal != "generalitat" && s.Portal != "idescat" && s.Route != "metadata" {
			keys = append(keys, s.Portal+"/"+s.DatasetID)
		}
	}
	var actual, sodaIDs []string
	for _, s := range seeds {
		if s.Portal == "generalitat" {
			sodaIDs = append(sodaIDs, s.DatasetID)
		} else {
			actual = append(actual, s.Portal+"/"+s.DatasetID)
		}
	}
	if !slices.Equal(keys, actual) || !slices.IsSorted(sodaIDs) {
		t.Fatal("unexpected catalogue order")
	}
	counts := map[string]int{}
	alternates := map[string]int{}
	for _, s := range seeds {
		counts[s.Portal]++
		if len(s.Options) > 1 {
			alternates[s.Portal]++
		}
		if len(s.Metadata) == 0 || len(s.Options) == 0 || s.Options[0].Limit != 5 || s.Options[0].DatasetID != s.DatasetID || s.Options[0].Portal != s.Portal {
			t.Fatalf("invalid seed %s/%s", s.Portal, s.DatasetID)
		}
		// Ensure every primary probe reaches a permitted data URL after parsing
		// the cached metadata. Stop before any network request or capture write.
		a := probe(t.Context(), "", s, s.Options[0], func(context.Context, string) (payload, error) { return payload{}, fail("test_stop", "") })
		if a.Code != "test_stop" || len(a.URLs) != 1 || len(a.Sources) != 1 || a.Sources[0].SHA256 != s.MetadataSource.SHA256 {
			t.Fatalf("%s/%s failed before requesting data: %s %s", s.Portal, s.DatasetID, a.Code, a.Detail)
		}
	}
	want := map[string]int{"generalitat": 1006, "reus": 119, "aoc": 957, "diba": 67, "barcelona": 496, "girona": 27}
	if !maps.Equal(counts, want) {
		t.Fatalf("unexpected census %v", counts)
	}
	t.Logf("datasets %v, with alternate resources %v", counts, alternates)
}

func TestSeedIdentity(t *testing.T) {
	a := Seed{Portal: "aoc", DatasetID: "a"}
	b := Seed{Portal: "reus", DatasetID: "a"}
	if _, err := seedIndex([]Seed{a, b}); err != nil {
		t.Fatal("publisher must scope the ID")
	}
	for _, list := range [][]Seed{{a, a}, {a, {Portal: "aoc"}}, {{DatasetID: "a"}}} {
		if _, err := seedIndex(list); err == nil {
			t.Fatal("accepted duplicate or incomplete seed")
		}
	}
}

func TestSeedOptions(t *testing.T) {
	raw := []byte(`{"resources":[
 {"size":"1024"},
 {"created":"2025-02-01","last_modified":"2026-01-01"},
 {"size":12},
 {"size":null},
 {"created":"2025-10-12"},
 {"size":90000000},
 {"size":"4"}
 ]}`)
	d := Dataset{ID: "test", Resources: []Resource{
		{ID: "large", Mode: "json"}, {ID: "new", Mode: "ckan_datastore"}, {ID: "small", Mode: "csv"}, {ID: "unknown", Mode: "csv"}, {ID: "old", Mode: "ckan_datastore"}, {ID: "over", Mode: "json"}, {ID: "skip", Mode: "metadata"},
	}}
	options, err := seedOptions("aoc", d, raw)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, q := range options {
		got = append(got, q.ResourceID)
	}
	if !slices.Equal(got, []string{"new", "old", "small", "large", "unknown", "over"}) {
		t.Fatal(got)
	}
	if _, err := seedOptions("aoc", d, []byte(`{"resources":[]}`)); err == nil {
		t.Fatal("accepted inconsistent package")
	}
}

func TestSeedSocrataMetadata(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "raw"), 0700); err != nil {
		t.Fatal(err)
	}
	const page = `{"resultSetSize":1,"results":[{"resource":{"type":"dataset","name":"Rows","id":"abcd-1234","columns_name":["Data","Codi"],"columns_field_name":["dia","codi"],"columns_datatype":["Calendar date","Text"]},"metadata":{"domain":"analisi.transparenciacatalunya.cat"}}]}`
	write := func(file string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save := func(data string) {
		t.Helper()
		b, err := json.Marshal([]map[string]any{{"url": sodaBase + "/api/catalog/v1?domains=" + socrataHost + "&only=datasets&limit=500&offset=0&order=dataset_id", "file": "raw/page-0.json", "access_date": "2026-12-23", "sha256": snapshot.Hash([]byte(data)), "entries": 1, "total": 1}})
		if err != nil {
			t.Fatal(err)
		}
		write("sources.json", b)
		write("raw/page-0.json", []byte(data))
	}
	save(page)
	seeds, err := sodaSeeds(dir)
	if err != nil || len(seeds) != 1 {
		t.Fatal(err)
	}
	s := seeds[0]
	if s.MetadataSource.Bytes != len(page) || s.MetadataSource.SHA256 != snapshot.Hash([]byte(page)) {
		t.Fatal("wrong parent source")
	}
	out, err := socrata(t.Context(), "describe", s.Options[0], func(context.Context, string) ([]byte, error) { return s.Metadata, nil })
	if err != nil {
		t.Fatal(err)
	}
	d := out.Datasets[0]
	want := []Field{{Name: "dia", Type: "Calendar date", Label: "Data"}, {Name: "codi", Type: "Text", Label: "Codi"}}
	if d.License != "" || !slices.Equal(d.Fields, want) {
		t.Fatal(d)
	}
	write("raw/page-0.json", []byte(page+" "))
	if _, err := sodaSeeds(dir); err == nil {
		t.Fatal("accepted changed page")
	}
	save(strings.Replace(page, `"Calendar date","Text"`, `"Text"`, 1))
	if _, err := sodaSeeds(dir); err == nil {
		t.Fatal("accepted unpaired column arrays")
	}
	save(strings.Replace(page, `"dia","codi"`, `"dia","dia"`, 1))
	if _, err := sodaSeeds(dir); err == nil {
		t.Fatal("accepted duplicate columns")
	}
}
