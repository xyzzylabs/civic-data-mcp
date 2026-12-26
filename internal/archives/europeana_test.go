package archives

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func edmFixture(id, set, provider string) string {
	return fmt.Sprintf(`<OAI-PMH xmlns="http://www.openarchives.org/OAI/2.0/"><responseDate>2026-12-25T23:00:00Z</responseDate>
 <request verb="GetRecord" metadataPrefix="edm" identifier="%[1]s">https://api.europeana.eu/oai</request>
 <GetRecord><record><header><identifier>%[1]s</identifier><datestamp>2020-07-30T10:46:00Z</datestamp><setSpec>%[2]s</setSpec></header>
 <metadata><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:ore="http://www.openarchives.org/ore/terms/" xmlns:edm="http://www.europeana.eu/schemas/edm/">
 <edm:ProvidedCHO rdf:about="%[1]s"/>
 <ore:Aggregation rdf:about="urn:agg"><edm:aggregatedCHO rdf:resource="%[1]s"/><edm:dataProvider rdf:resource="%[3]s"/><edm:rights rdf:resource="urn:license"/></ore:Aggregation>
 <ore:Proxy><edm:europeanaProxy>true</edm:europeanaProxy><dc:title>Other</dc:title></ore:Proxy>
 <ore:Proxy><edm:europeanaProxy>false</edm:europeanaProxy><ore:proxyFor rdf:resource="%[1]s"/><ore:proxyIn rdf:resource="urn:agg"/>
 <dc:title>Film</dc:title><dc:publisher>Biblioteca de Catalunya</dc:publisher><dc:date>1904</dc:date></ore:Proxy>
 </rdf:RDF></metadata></record></GetRecord></OAI-PMH>`, id, set, provider)
}

func TestEuropeanaProviderBinding(t *testing.T) {
	a, _ := lookup("europeana")
	q := Request{Archive: a.ID, Action: "record", Identifier: a.ExampleItem}
	raw, err := address(a, q, "")
	if err != nil {
		t.Fatal(err)
	}
	body := edmFixture(q.Identifier, a.ExampleSet, "urn:provider")
	root := t.TempDir()
	p, err := fixture(t, root, q, raw, body)
	if err != nil || len(p.Preview) != 1 {
		t.Fatalf("GetRecord: %v", err)
	}
	item := p.Preview[0]
	if item.HeaderOnly || strings.Join(item.Titles, ",") != "Film" || strings.Join(item.Dates, ",") != "1904" || strings.Join(item.Rights, ",") != "urn:license" {
		t.Fatal(item)
	}
	for _, s := range []string{"<edm:ProvidedCHO rdf:about=", "<ore:proxyIn rdf:resource=", "<edm:aggregatedCHO rdf:resource=", "<ore:proxyFor rdf:resource=", "<request verb="} {
		if _, err := fixture(t, root, q, raw, strings.Replace(body, s+`"`, s+`"bad`, 1)); err == nil {
			t.Fatal("accepted", s)
		}
	}
	for _, r := range []Request{
		{Archive: a.ID, Action: "records"}, {Archive: a.ID, Action: "records", Set: "/"},
		{Archive: a.ID, Action: "records", Set: a.ExampleSet, From: "2025-02-29"},
		{Archive: a.ID, Action: "record", Identifier: a.ExampleItem + "?a=b"},
		{Archive: a.ID, Action: "sets", Identifier: a.ExampleItem},
	} {
		if _, err := address(a, r, ""); err == nil {
			t.Fatal("accepted", r)
		}
	}
}

func TestEuropeanaHeaders(t *testing.T) {
	a, _ := lookup("europeana")
	q := Request{Archive: a.ID, Action: "records", Set: "08625"}
	raw, err := address(a, q, "")
	if err != nil || raw != a.Endpoint+"?metadataPrefix=edm&set=08625&verb=ListIdentifiers" {
		t.Fatal(raw, err)
	}
	root := t.TempDir()
	body := `<OAI-PMH xmlns="http://www.openarchives.org/OAI/2.0/"><responseDate>2026-12-25T23:00:00Z</responseDate>
 <request verb="ListIdentifiers" metadataPrefix="edm" set="08625">https://api.europeana.eu/oai</request>
 <ListIdentifiers><header><identifier>http://data.europeana.eu/item/08625/a</identifier><datestamp>2020-07-30T10:46:00Z</datestamp><setSpec>08625</setSpec></header>
 <header><identifier>http://data.europeana.eu/item/08625/b</identifier><datestamp>2020-07-30T10:46:00Z</datestamp><setSpec>08625</setSpec></header>
 <resumptionToken cursor="0" completeListSize="3">next+</resumptionToken></ListIdentifiers></OAI-PMH>`
	p, err := fixture(t, root, q, raw, body)
	if err != nil || p.Items != 2 || !p.More || !p.Preview[0].HeaderOnly {
		t.Fatal(p, err)
	}
	if _, err := fixture(t, root, q, raw, strings.Replace(body, "/08625/b", "/08625/a", 1)); err == nil {
		t.Fatal("duplicate ID")
	}
	if _, err := fixture(t, root, q, raw, strings.Replace(body, "/08625/b", "/773/b", 1)); err == nil {
		t.Fatal("wrong set")
	}
	if next, err := address(a, q, "next+"); err != nil || next != a.Endpoint+"?resumptionToken=next%2B&verb=ListIdentifiers" {
		t.Fatal(next, err)
	}
}

func TestEuropeanaOffline(t *testing.T) {
	dir := os.Getenv("CIVIC_EUROPEANA_FIXTURES")
	if dir == "" {
		t.Skip("no public metadata samples supplied")
	}
	a, _ := lookup("europeana")
	for _, c := range []struct {
		name, action, set, id, day, query string
		n                                 int
	}{
		{"sets", "sets", "", "", "", "", 2000},
		{"filmids", "records", "08625", "", "", "", 53},
		{"filmdays", "records", "08625", "", "2020-07-30", "", 53},
		{"mdcids", "records", "773", "", "", "", 300},
		{"film", "record", "", a.ExampleItem, "", "Cristóbal", 1},
		{"mdc", "record", "", europeanaPrefix + "773/https___catalonica_bnc_cat_catalonicahub_lod_oai_mdc_csuc_cat_ActesOC____1027_ent0", "", "Llibre", 1},
		{"vangogh", "record", "", europeanaPrefix + "90402/SK_A_3262", "", "Zelfportret", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := Request{Archive: a.ID, Action: c.action, Set: c.set, Identifier: c.id, From: c.day, Until: c.day}
			raw, err := address(a, q, "")
			if err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(dir, c.name+".xml"))
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			p, err := fixture(t, root, q, raw, string(b))
			if err != nil || p.Items != c.n {
				t.Fatal(p.Items, err)
			}
			results, err := search(t.Context(), root, Search{Capture: p.CaptureID, Kind: p.Kind, Query: c.query})
			if err != nil || results.Total != c.n || results.Rows[0].HeaderOnly != (q.Action == "records") {
				t.Fatal(results.Total, err)
			}
			t.Log(p.URL, p.SHA256, p.Items)
			if c.name == "sets" {
				next := Request{Archive: a.ID, Action: "next", Previous: p.CaptureID, DryRun: true}
				dry, err := fixture(t, root, next, "", "")
				if err != nil {
					t.Fatal(err)
				}
				b, err := os.ReadFile(filepath.Join(dir, "more.xml"))
				if err != nil {
					t.Fatal(err)
				}
				next.DryRun = false
				last, err := fixture(t, root, next, dry.URL, string(b))
				if err != nil || last.More || last.Items != 299 {
					t.Fatal(last.Items, err)
				}
				// The saved pages overlap on set 91670.
				all, err := search(t.Context(), root, Search{Archive: a.ID, Kind: "sets"})
				if err != nil || all.Distinct != 2298 || all.Total != 2299 {
					t.Fatal(all.Total, all.Distinct, err)
				}
				t.Log(last.URL, last.SHA256, last.Items)
			}
		})
	}
}
