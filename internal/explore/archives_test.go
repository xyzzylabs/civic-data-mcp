package explore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
)

func savedArchivePage(t *testing.T, root, day string) string {
	t.Helper()
	const body = `<OAI-PMH xmlns="http://www.openarchives.org/OAI/2.0/"><responseDate>2024-01-02T00:00:00Z</responseDate>
 <request verb="ListRecords" metadataPrefix="oai_dc">https://repositori.filmoteca.cat/oai/request</request>
 <ListRecords><record><header><identifier>oai:repositori.filmoteca.cat:11091/1</identifier><datestamp>2022-01-01T10:00:00Z</datestamp></header>
 <metadata><dc xmlns="http://www.openarchives.org/OAI/2.0/oai_dc/" xmlns:t="http://purl.org/dc/elements/1.1/">
 <t:title>Barcelona</t:title><t:title>Història del tramvia</t:title><t:date>1937-01-01</t:date><t:date>2022-01-01T10:00:00Z</t:date>
 </dc></metadata></record></ListRecords></OAI-PMH>`
	raw, err := json.Marshal(struct {
		Version    string           `json:"version"`
		Request    archives.Request `json:"request"`
		AccessDate string           `json:"access_date"`
		Data       []byte           `json:"data"`
	}{"archive-metadata/v1", archives.Request{Archive: "filmoteca", Action: "records"}, day, []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	id := snapshot.Hash(raw)
	dir := filepath.Join(root, "archive-pages")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, id+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestUnifiedSearch(t *testing.T) {
	root := t.TempDir()
	first := savedArchivePage(t, root, "2024-02-01")
	second := savedArchivePage(t, root, "2024-02-02")
	r := registered(library(t), nil, nil)
	result := r.call(t, root, "search", `{"query":"Barcelona"}`).(Page)
	if result.ByOrigin["pack"] < 1 || result.ByOrigin["archive"] != 1 || result.Matches[0].Record == nil {
		t.Fatal(result.ByOrigin)
	}
	hit := result.Matches[0]
	if hit.Record.Capture != second || hit.Observations != 2 || hit.CaptureID != "" || hit.SourceKey != "" || hit.Year != "" || hit.City != "" || hit.ArchiveSHA256 == "" {
		t.Fatal(hit)
	}
	for _, test := range []struct {
		q    string
		want int
	}{
		{`{"query":"historia tramvia","archive":"filmoteca","archive_year":"1937"}`, 1},
		{`{"query":"historia tramvia","archive_year":"2022"}`, 0},
		{`{"query":"historia tramvia","city":"barcelona"}`, 0},
		{`{"query":"historia tramvia","exclude_archives":true}`, 0},
		{`{"archive_capture_id":"` + first + `"}`, 1},
	} {
		if got := r.call(t, root, "search", test.q).(Page); got.Total != test.want {
			t.Fatal(test.q, got.Total)
		}
	}
	for _, raw := range []string{`{"archive":"unknown"}`, `{"archive":"filmoteca","origin":"catalog"}`, `{"origin":"archive","edition_year":"1937"}`, `{"archive_year":"2000","exclude_archives":true}`, `{"archive":"filmoteca","live_portals":["barcelona"]}`} {
		if _, err := r["search"].Run(root, []byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	univ := registered(nil, &inventory.Configuration{Profile: inventory.UniversalProfile}, nil)
	if got := univ.call(t, root, "search", "{}").(Page); got.Total != 0 {
		t.Fatal("unselected provider")
	}
	if _, err := univ["search"].Run(root, []byte(`{"origin":"archive"}`)); err == nil {
		t.Fatal("unselected provider")
	}
	if err := os.WriteFile(filepath.Join(root, "archive-pages", first+".json"), []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := r["search"].Run(root, []byte("{}")); err == nil {
		t.Fatal("digest mismatch accepted")
	}
	if got := r.call(t, root, "search", `{"origin":"pack"}`).(Page); got.Total == 0 {
		t.Fatal("isolated pack search")
	}
}

func TestArchiveScanLimit(t *testing.T) {
	root := t.TempDir()
	id := savedArchivePage(t, root, "2024-02-01")
	for n := 0; n < 128; n++ {
		if err := os.WriteFile(filepath.Join(root, "archive-pages", fmt.Sprintf("%064x.json", n)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := registered(library(t), nil, nil)
	page := r.call(t, root, "search", "{}").(Page)
	if page.Total == 0 || page.ArchiveError != "budget_exceeded" || page.ByOrigin["archive"] != 0 {
		t.Fatal(page.ArchiveError, page.Total)
	}
	if _, err := r["search"].Run(root, []byte(`{"origin":"archive"}`)); err == nil {
		t.Fatal("unbounded search")
	}
	if got := r.call(t, root, "search", `{"archive_capture_id":"`+id+`"}`).(Page); got.Total != 1 {
		t.Fatal("pinned record")
	}
}

func TestArchivePageOrdering(t *testing.T) {
	run := func(offset, limit int) Page {
		idx := index{page: Page{ByOrigin: map[string]int{"pack": 7, "archive": 4}}}
		for n := 0; n < 11; n++ {
			from := "pack"
			if n >= 7 {
				from = "archive"
			}
			idx.rows = append(idx.rows, record{Hit: Hit{Origin: from, DatasetID: fmt.Sprintf("%02d", n)}, score: 20 - n})
		}
		p, err := idx.finish(offset, limit)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	all := run(0, 20)
	if all.Matches[1].Origin != "archive" || !reflect.DeepEqual(all.Matches, slices.Concat(run(0, 3).Matches, run(3, 8).Matches)) {
		t.Fatal("page-dependent order")
	}
}

func TestUnifiedSavedSources(t *testing.T) {
	root := os.Getenv("CIVIC_UNIFIED_STORE")
	if root == "" {
		t.Skip("set CIVIC_UNIFIED_STORE for real metadata checks")
	}
	r := registered(library(t), nil, nil)
	page := r.call(t, root, "search", `{"query":"Barcelona"}`).(Page)
	if page.ByOrigin["archive"] == 0 || page.ByOrigin["catalog"] == 0 || page.ByOrigin["pack"] == 0 {
		t.Fatal(page.ByOrigin)
	}
	abeja := r.call(t, root, "search", `{"origin":"archive","query":"La Abeja","archive_year":"1862"}`).(Page)
	if abeja.Total != 1 || abeja.Matches[0].Observations != 2 || !slices.Equal(abeja.Matches[0].ArchiveViews, []string{"arca", "europeana"}) {
		t.Fatal(abeja)
	}
}
