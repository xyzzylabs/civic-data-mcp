package archives

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBibliotecaRecordScope(t *testing.T) {
	for _, name := range []string{"arca", "bc"} {
		t.Run(name, func(t *testing.T) {
			a, ok := lookup(name)
			if !ok {
				t.Fatal("missing archive")
			}
			provider := arcaProvider
			if name == "bc" {
				provider = mdcProvider
			}
			q := Request{Archive: name, Action: "record", Identifier: a.ExampleItem}
			raw, err := address(a, q, "")
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(raw)
			if err != nil || u.Host != "api.europeana.eu" || u.Path != "/oai/record/" || u.Query().Get("identifier") != a.ExampleItem || u.Query().Get("verb") != "GetRecord" {
				t.Fatal("expected pinned Europeana request", raw)
			}
			data := edmFixture(a.ExampleItem, a.ExampleSet, provider)
			root := t.TempDir()
			page, err := fixture(t, root, q, raw, data)
			if err != nil || page.Items != 1 || page.Preview[0].ID != q.Identifier || page.Preview[0].HeaderOnly {
				t.Fatal("valid record rejected", page, err)
			}
			invalidData := []string{
				strings.ReplaceAll(data, provider, provider+"0"),
				strings.ReplaceAll(data, a.ExampleItem, a.ExampleItem+"x"),
			}
			if name == "bc" {
				for _, value := range []string{"Different publisher", "&lt;div&gt;Biblioteca de Catalunya&lt;/div&gt;"} {
					invalidData = append(invalidData, strings.ReplaceAll(data, "Biblioteca de Catalunya", value))
				}
			}
			for _, badData := range invalidData {
				if _, err := fixture(t, root, q, raw, badData); err == nil {
					t.Fatal("accepted out-of-scope record")
				}
			}
		})
	}
}

func TestBibliotecaQueries(t *testing.T) {
	arca, _ := lookup("arca")
	bc, _ := lookup("bc")
	for _, q := range []Request{
		{Archive: "bc", Action: "record", Identifier: arca.ExampleItem},
		{Archive: "arca", Action: "record", Identifier: bc.ExampleItem},
		{Archive: "arca", Action: "record", Identifier: arca.ExampleItem + "?a=b"},
		{Archive: "arca", Action: "records", Set: bc.ExampleSet},
		{Archive: "bc", Action: "records", Set: bc.ExampleSet},
		{Archive: "bc", Action: "sets"},
		{Archive: "arca", Action: "sets"},
	} {
		a, _ := lookup(q.Archive)
		if _, err := address(a, q, ""); err == nil {
			t.Fatalf("accepted out-of-scope request %+v", q)
		}
	}
	for _, set := range []string{"", arca.ExampleSet} {
		raw, err := address(arca, Request{Archive: "arca", Action: "records", Set: set}, "")
		if err != nil || !strings.Contains(raw, "set=1087") || !strings.Contains(raw, "verb=ListIdentifiers") {
			t.Fatal("ARCA listing must stay scoped", raw, err)
		}
	}
}

func TestBibliotecaARCAHeaders(t *testing.T) {
	a, _ := lookup("arca")
	q := Request{Archive: a.ID, Action: "records"}
	raw, err := address(a, q, "")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	body := `<OAI-PMH xmlns="http://www.openarchives.org/OAI/2.0/"><responseDate>2026-12-25T23:00:00Z</responseDate>
<request verb="ListIdentifiers" metadataPrefix="edm" set="1087">https://api.europeana.eu/oai</request>
<ListIdentifiers><header><identifier>` + a.ExampleItem + `</identifier><datestamp>2020-07-30T10:46:00Z</datestamp><setSpec>1087</setSpec></header>
<resumptionToken cursor="0" completeListSize="3">more</resumptionToken></ListIdentifiers></OAI-PMH>`
	page, err := fixture(t, root, q, raw, body)
	if err != nil || !page.More || page.Next == nil || page.Items != 1 || !page.Preview[0].HeaderOnly {
		t.Fatal(page, err)
	}
	next := *page.Next
	next.DryRun = true
	if preview, err := fixture(t, root, next, "", ""); err != nil || preview.URL != a.Endpoint+"?resumptionToken=more&verb=ListIdentifiers" {
		t.Fatal(preview, err)
	}
	if _, err := fixture(t, root, q, raw, strings.Replace(body, "arca_bnc_cat", "wrong_source", 1)); err == nil {
		t.Fatal("accepted foreign identifier in ARCA set")
	}
}

// Optional offline replay against locally held Europeana responses.
// Normal tests use generated metadata and never contact the publisher.
func TestBibliotecaOfflineSamples(t *testing.T) {
	dir := os.Getenv("CIVIC_BIBLIOTECA_FIXTURES")
	if dir == "" {
		t.Skip("no public metadata samples supplied")
	}
	for _, c := range []struct{ file, archive, title string }{
		{"arca-first.xml", "arca", "La Abeja"},
		{"bc-map.xml", "bc", "Islas Marianas"},
		{"arca-ids.xml", "arca", ""},
	} {
		a, _ := lookup(c.archive)
		q := Request{Archive: c.archive, Action: "record", Identifier: a.ExampleItem}
		if c.title == "" {
			q.Action = "records"
			q.Identifier = ""
		}
		raw, err := address(a, q, "")
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, c.file))
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		page, err := fixture(t, root, q, raw, string(data))
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		results, err := search(t.Context(), root, Search{Archive: c.archive, Capture: page.CaptureID, Query: c.title})
		if err != nil || results.Total != page.Items || len(results.Rows) == 0 || results.Rows[0].ID != a.ExampleItem || results.Rows[0].HeaderOnly != (c.title == "") {
			t.Errorf("%s: replay mismatched, items=%d err=%v", c.file, page.Items, err)
		}
		t.Log(c.file, page.Items, page.SHA256)
	}
}
