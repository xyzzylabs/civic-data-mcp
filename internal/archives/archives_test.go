package archives

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const endpoint = "https://repositori.filmoteca.cat/oai/request"
const objectID = "oai:repositori.filmoteca.cat:11091/123"
const entry = `<record><header><identifier>` + objectID + `</identifier><datestamp>2020-05-01T22:45:00Z</datestamp><setSpec>films</setSpec></header>
<metadata><oai_dc:dc xmlns:oai_dc="http://www.openarchives.org/OAI/2.0/oai_dc/" xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>La ciutat</dc:title><dc:title>The City</dc:title><dc:subject>Estació</dc:subject>
<dc:date>2020-05-01T22:45:00Z</dc:date><dc:date>1927</dc:date>
<dc:rights>Contact &lt;a href="mailto:test@example.org"&gt;test@example.org&lt;/a&gt;</dc:rights>
</oai_dc:dc></metadata></record>`

func oaiXML(args, body string) string {
	return `<OAI-PMH xmlns="http://www.openarchives.org/OAI/2.0/"><responseDate>2020-06-02T00:00:00Z</responseDate><request ` + args + `>http://repositori.filmoteca.cat/oai/request</request>` + body + `</OAI-PMH>`
}
func fixture(t *testing.T, root string, q Request, expect, body string) (Page, error) {
	t.Helper()
	read := func(_ context.Context, raw string, limit int64) ([]byte, error) {
		if raw != expect || limit != maxResponse {
			t.Fatalf("unexpected request %s", raw)
		}
		return []byte(body), nil
	}
	return capture(t.Context(), root, q, read, func() time.Time { return time.Date(2020, 6, 2, 0, 0, 0, 0, time.UTC) })
}
func checkCode(t *testing.T, err error, want string) {
	t.Helper()
	var x *snapshot.Error
	if !errors.As(err, &x) || x.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
}

func TestOAICollectionAndResume(t *testing.T) {
	root := t.TempDir()
	q := Request{Archive: "filmoteca", Action: "records", Set: "films", From: "2020-05-01", Until: "2020-05-01", DryRun: true}
	raw := endpoint + "?from=2020-05-01T00%3A00%3A00Z&metadataPrefix=oai_dc&set=films&until=2020-05-01T23%3A59%3A59Z&verb=ListRecords"
	dry, err := fixture(t, root, q, "", "")
	if err != nil || !dry.DryRun || dry.URL != raw {
		t.Fatal(dry, err)
	}
	if _, err = os.Stat(filepath.Join(root, folder)); !os.IsNotExist(err) {
		t.Fatal("preview wrote the store")
	}
	q.DryRun = false
	payload := oaiXML(`verb="ListRecords" metadataPrefix="oai_dc" from="2020-05-01T00:00:00Z" until="2020-05-01T23:59:59Z" set="films"`, `<ListRecords>`+entry+`<resumptionToken completeListSize="2" cursor="0">a/+&amp;</resumptionToken></ListRecords>`)
	p, err := fixture(t, root, q, raw, payload)
	if err != nil || p.Items != 1 || *p.Total != 2 || p.Next == nil || p.SHA256 != snapshot.Hash([]byte(payload)) {
		t.Fatal(p, err)
	}
	item := p.Preview[0]
	if item.ID != objectID || len(item.Titles) != 2 || strings.Contains(item.Rights[0], "@") || item.Link != "https://hdl.handle.net/11091/123" {
		t.Fatal(item)
	}
	again, err := fixture(t, root, q, raw, payload)
	if err != nil || again.CaptureID != p.CaptureID {
		t.Fatal(err)
	}
	next := endpoint + "?resumptionToken=a%2F%2B%26&verb=ListRecords"
	reply := oaiXML(`verb="ListRecords" resumptionToken="a/+&amp;"`, `<ListRecords><record><header status="deleted"><identifier>oai:repositori.filmoteca.cat:11091/456</identifier><datestamp>2020-05-01T21:40:00Z</datestamp></header></record><resumptionToken/></ListRecords>`)
	n, err := fixture(t, root, *p.Next, next, reply)
	if err != nil || n.More || !n.Preview[0].Deleted || n.Preview[0].Link != "" {
		t.Fatal(n, err)
	}
	_, err = fixture(t, root, *p.Next, next, strings.Replace(reply, "</header>", "<setSpec>unrelated</setSpec></header>", 1))
	checkCode(t, err, "invalid_archive")
	cross := *p.Next
	cross.Archive = "ub"
	_, err = fixture(t, root, cross, "", "")
	checkCode(t, err, "invalid_request")
	for _, test := range []struct {
		q    Search
		want int
	}{
		{Search{}, 2}, {Search{Query: "estacio city", Year: "1927"}, 1}, {Search{Year: "2020"}, 0}, {Search{Set: "films"}, 1}, {Search{Capture: p.CaptureID}, 1}, {Search{Identifier: objectID}, 1},
	} {
		got, err := search(t.Context(), root, test.q)
		if err != nil || got.Total != test.want {
			t.Fatal(test.q, got, err)
		}
	}
	cut, err := search(t.Context(), root, Search{Limit: 1})
	if err != nil || cut.Next == nil || *cut.Next != 1 || cut.Total != 2 {
		t.Fatal(cut, err)
	}
	path := filepath.Join(root, folder, p.CaptureID+".json")
	if os.Chmod(path, 0600) != nil || os.WriteFile(path, []byte("changed"), 0600) != nil {
		t.Fatal("fixture tamper")
	}
	_, err = search(t.Context(), root, Search{})
	checkCode(t, err, "digest_mismatch")
	_, err = fixture(t, root, *p.Next, "", "")
	checkCode(t, err, "digest_mismatch")
}

func TestArchiveRejectsUnboundPages(t *testing.T) {
	root := t.TempDir()
	q := Request{Archive: "filmoteca", Action: "records", Set: "films"}
	raw := endpoint + "?metadataPrefix=oai_dc&set=films&verb=ListRecords"
	good := oaiXML(`verb="ListRecords" metadataPrefix="oai_dc" set="films"`, "<ListRecords>"+entry+"</ListRecords>")
	for _, v := range []string{
		"not xml", good + good,
		strings.Replace(good, "<header>", `<header status="deleted" status="">`, 1),
		strings.Replace(good, "<header>", `<header xmlns:x="urn:other" x:status="deleted">`, 1), "<!DOCTYPE test>" + good,
		strings.Replace(good, "http://repositori.", "http://elsewhere.", 1),
		strings.Replace(good, `set="films"`, `set="maps"`, 1),
		strings.Replace(good, "<setSpec>films", "<setSpec>other", 1),
		strings.Replace(good, "<identifier>", "<identifier>other</identifier><identifier>", 1),
		strings.Replace(good, entry, entry+entry, 1),
		strings.Replace(good, "2020-05-01", "2020-02-31", 1),
		strings.Replace(good, "oai:repositori", "oai:other", 1),
	} {
		if _, err := fixture(t, root, q, raw, v); err == nil {
			t.Errorf("accepted malformed reply: %.60s", v)
		}
	}
	missing := oaiXML(`verb="GetRecord" metadataPrefix="oai_dc" identifier="`+objectID+`"`, `<error code="idDoesNotExist">missing</error>`)
	_, err := fixture(t, root, Request{Archive: "filmoteca", Action: "record", Identifier: objectID}, endpoint+"?identifier=oai%3Arepositori.filmoteca.cat%3A11091%2F123&metadataPrefix=oai_dc&verb=GetRecord", missing)
	checkCode(t, err, "not_found")
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal("invalid responses were installed")
	}
}
func TestArchiveRequestBounds(t *testing.T) {
	root := t.TempDir()
	for _, q := range []Request{
		{Archive: "filmoteca", Action: "sets", From: "2024-01-01"},
		{Archive: "filmoteca", Action: "record", Identifier: "oai:diposit.ub.edu:2445/2"},
		{Archive: "filmoteca", Action: "records", Set: "test&x=3"},
		{Archive: "filmoteca", Action: "records", From: "2022-01-02", Until: "2022-01-01"},
		{Archive: "ub", Action: "records", From: "2021-02-29"},
		{Archive: "icgc", Action: "sets"}, {Archive: "mdc", Action: "record", Identifier: "../x:4"},
		{Archive: "filmoteca", Action: "next", Previous: "../x"},
	} {
		_, err := fixture(t, root, q, "", "")
		checkCode(t, err, "invalid_request")
	}
	for _, raw := range []string{`{"url":"https://example.org/"}`, `{"archive":"filmoteca","action":"sets","token":"x"}`} {
		_, err := CaptureTool().Run(root, []byte(raw))
		checkCode(t, err, "invalid_request")
	}
	for _, tool := range Tools() {
		if _, err := tool.Run(root, []byte("{}")); err != nil {
			t.Fatal(err)
		}
	}
}
func TestIIIFManifestIdentity(t *testing.T) {
	root := t.TempDir()
	q := Request{Archive: "icgc", Action: "record", Identifier: "test:89"}
	raw := "https://cartotecadigital.icgc.cat/iiif/2/test:89/manifest.json"
	body := `{"@context":"http://iiif.io/api/presentation/2/context.json","@type":"sc:Manifest","@id":"https://cdm21055.contentdm.oclc.org/iiif/test:89/manifest.json","label":"Recull","metadata":[{"label":"Any original","value":"1912"},{"label":"Disponible des de","value":"2019"}],"sequences":[{"@id":"https://example.org/image"}]}`
	for _, b := range []string{strings.Replace(body, "test:89", "test:90", 1), strings.Replace(body, "cdm21055", "cdm21058", 1), strings.Replace(body, `"label":"Recull"`, `"label":"a","label":"b"`, 1)} {
		_, err := fixture(t, root, q, raw, b)
		checkCode(t, err, "invalid_archive")
	}
	p, err := fixture(t, root, q, raw, body)
	if err != nil || p.Items != 1 || len(p.Preview[0].Dates) != 1 || p.Preview[0].Dates[0] != "1912" {
		t.Fatal(p, err)
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "example.org") {
		t.Fatal("returned media reference")
	}
}
func TestSetDuplicates(t *testing.T) {
	root := t.TempDir()
	s := `<set><setSpec>photos</setSpec><setName>Fons fotogràfic</setName></set>`
	q := Request{Archive: "filmoteca", Action: "sets"}
	body := oaiXML(`verb="ListSets"`, "<ListSets>"+s+s+"</ListSets>")
	p, err := fixture(t, root, q, endpoint+"?verb=ListSets", body)
	if err != nil || p.Items != 1 || p.Duplicates != 1 {
		t.Fatal(p, err)
	}
	_, err = fixture(t, root, q, endpoint+"?verb=ListSets", strings.Replace(body, "Fons", "Alt", 1))
	checkCode(t, err, "invalid_archive")
}

func TestSearchBeforeDisplayLimits(t *testing.T) {
	var values []string
	for j := 0; j < 13; j++ {
		values = append(values, string(rune('a'+j)))
	}
	item := Item{Titles: []string{strings.Repeat("description ", 40) + "Col·lecció"}, Subjects: append(values[:len(values):len(values)], "Raval"), Dates: append(values, "1937")}
	item.clean()
	shown := item.display()
	if !shown.Truncated || len(shown.Subjects) != 12 || strings.Contains(shown.Titles[0], "Col") {
		t.Fatal(shown)
	}
	if !item.matches(Search{Year: "1937"}, []string{"raval", "leccio"}) {
		t.Fatal("display truncation affected search")
	}
}

func TestReferenceDirectoryIsSeparateFromCapture(t *testing.T) {
	root := t.TempDir()
	d, err := list(root, DirectoryRequest{})
	if err != nil || len(d.Repositories) != 12 || len(d.References) == 0 {
		t.Fatal(err, len(d.Repositories), len(d.References))
	}
	for _, q := range []string{"ICRC", "Red Cross", "Cruz Roja", "Creu Roja", "МККК", "CICR", "Barcelona 1938", "bombardeig 1938", "гражданская война"} {
		page, err := list(root, DirectoryRequest{Category: "reference_only", Query: q})
		if err != nil || len(page.Repositories) != 0 || len(page.References) != 1 || page.References[0].Publisher != "icrc" || len(page.References[0].Links) != 1 {
			t.Fatal(q, page, err)
		}
	}
	page, err := list(root, DirectoryRequest{Query: "refugees"})
	if err != nil || len(page.References) != 1 || len(page.References[0].Links) != 0 {
		t.Fatal(page, err)
	}
	page, err = list(root, DirectoryRequest{Query: "Filmoteca", Category: "metadata"})
	if err != nil || len(page.References) != 0 || len(page.Repositories) != 1 || page.Repositories[0].ID != "filmoteca" {
		t.Fatal(page, err)
	}
	for _, q := range []DirectoryRequest{{Query: "???"}, {Category: "capture"}, {Query: strings.Repeat("a ", 25)}} {
		if _, err = list(root, q); err == nil {
			t.Fatal(q)
		}
	}
	for _, s := range d.References {
		if _, ok := lookup(s.Publisher); ok {
			t.Fatal("reference-only publisher in adapter registry")
		}
		for _, dry := range []bool{false, true} {
			_, err = capture(t.Context(), root, Request{Archive: s.Publisher, Action: "record", Identifier: "24921", DryRun: dry}, func(context.Context, string, int64) ([]byte, error) {
				t.Fatal("unexpected network read")
				return nil, nil
			}, time.Now)
			checkCode(t, err, "invalid_request")
		}
		_, err = search(t.Context(), root, Search{Archive: s.Publisher})
		checkCode(t, err, "invalid_request")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
