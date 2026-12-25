package portals

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func expandedReceipt(u string, b []byte) Source {
	return Source{URL: u, Bytes: len(b), AccessDate: "2025-05-01", SHA256: snapshot.Hash(b)}
}

func expandedSocrata() (Seed, Request) {
	q := Request{Portal: "generalitat", DatasetID: "abcd-1234", Limit: 5}
	catalog := sodaBase + "/api/catalog/v1?domains=" + socrataHost + "&only=datasets&limit=500&offset=0&order=dataset_id"
	meta := []byte(`{"assetType":"dataset","id":"abcd-1234","name":"Rows","columns":[{"fieldName":"dia","dataTypeName":"Calendar date"},{"fieldName":"unused","dataTypeName":"Text"}]}`)
	s := Seed{Portal: q.Portal, DatasetID: q.DatasetID, Route: "socrata", Metadata: meta, MetadataSource: expandedReceipt(catalog, []byte("bulk")), Options: []Request{q}}
	q.Columns, q.Limit = []string{"dia"}, 500
	return s, q
}

func TestExpandedSocrata(t *testing.T) {
	s, q := expandedSocrata()
	q.Offset = 42
	// A page larger than the interactive output budget, plus one lookahead.
	body := []byte("[" + strings.Repeat(`{"dia":"`+strings.Repeat("x", 1100)+`"},`, 500) + "{}]")
	reads := 0
	read := func(_ context.Context, raw string) (payload, error) {
		reads++
		u, err := url.Parse(raw)
		if err != nil || u.Path != "/resource/abcd-1234.json" || u.Query().Get("$limit") != "501" ||
			u.Query().Get("$offset") != "42" || u.Query().Get("$select") != "dia" || u.Query().Get("$order") != ":id" {
			t.Fatal(raw)
		}
		return payload{expandedReceipt(raw, body), body}, nil
	}
	if _, _, err := execute(t.Context(), "query", q, read); err == nil || reads != 0 {
		t.Fatal("interactive query accepted an expanded page")
	}
	out, raw, err := expanded(t.Context(), s, q, read)
	if err != nil || reads != 1 || !bytes.Equal(raw, body) {
		t.Fatal(reads, err)
	}
	if len(out.Rows) != 500 || !out.More || out.Total != nil || out.NextOffset == nil || *out.NextOffset != 542 ||
		len(out.Sources) != 2 || !s.MatchesSource(out.Sources[0]) || !reflect.DeepEqual(out.Request, q) ||
		len(out.Datasets[0].Fields) != 2 || out.Datasets[0].Fields[0].Type != "Calendar date" {
		t.Fatal("incorrect page bounds, metadata or receipts")
	}
	s.Options = []Request{q} // A saved sample only needs the selected resource.
	replay, err := ReplayExpanded(t.Context(), s, q, out.Sources[1], raw)
	if err != nil || !reflect.DeepEqual(out, replay) {
		t.Fatal("non-reproducible page", err)
	}
	q.Offset++
	if _, err := ReplayExpanded(t.Context(), s, q, out.Sources[1], raw); err == nil {
		t.Fatal("replayed a page at another offset")
	}
}

func TestExpandedCKAN(t *testing.T) {
	q := Request{Portal: "barcelona", DatasetID: ckanPID, ResourceID: ckanRID, Limit: 500, Offset: 2, Columns: []string{"MM"}}
	catalog := ckanSites[q.Portal] + "/api/3/action/package_search?rows=1000&sort=name%20asc"
	s := Seed{Portal: q.Portal, DatasetID: q.DatasetID, Route: "ckan_datastore", Options: []Request{q},
		Metadata: ckanSuccess(ckanFixture(ckanDS)), MetadataSource: expandedReceipt(catalog, []byte("bulk"))}
	raw := ckanSuccess(`{"resource_id":"` + ckanRID + `","limit":500,"offset":2,"total":3,"fields":[{"id":"_id","type":"int"},{"id":"MM","type":"numeric"}],"records":[{"_id":3,"MM":7}]}`)
	endpoint := ckanSites[q.Portal] + "/api/3/action/datastore_search?limit=500&offset=2&resource_id=" + ckanRID + "&sort=_id+asc"
	src := expandedReceipt(endpoint, raw)
	out, err := ReplayExpanded(t.Context(), s, q, src, raw)
	if err != nil || out.Total == nil || *out.Total != 3 || out.More || out.NextOffset != nil ||
		len(out.Rows) != 1 || len(out.Rows[0]) != 1 || out.Rows[0]["MM"] == nil || out.Datasets[0].Fields[1].Type != "numeric" {
		t.Fatal(out, err)
	}
	q.Columns = []string{"unknown"}
	if _, err := ReplayExpanded(t.Context(), s, q, src, raw); err == nil {
		t.Fatal("accepted a missing projection column")
	}
	q.Columns = []string{"MM"}
	other := bytes.ReplaceAll(raw, []byte(ckanRID), []byte(ckanOther))
	if _, err := ReplayExpanded(t.Context(), s, q, expandedReceipt(endpoint, other), other); err == nil {
		t.Fatal("accepted another resource")
	}
}

func TestExpandedCIDO(t *testing.T) {
	const base = "https://api.diba.cat/dadesobertes/cido/v1/convenis"
	const item = `{"format":"JSON","accessURL":"` + base + `?filter[idAmbit]=70&amp;sort=-maxDataPublicacioDocument"}`
	meta, err := dibaFake(t, item, "", "")(t.Context(), dibaCatalog)
	if err != nil {
		t.Fatal(err)
	}
	key := snapshot.Hash([]byte("JSON\n" + base + "?filter[idAmbit]=70&sort=-maxDataPublicacioDocument"))[:24]
	q := Request{Portal: "diba", DatasetID: dibaTestID, ResourceID: key, Limit: 100, Columns: []string{"day"}}
	s := Seed{Portal: q.Portal, DatasetID: q.DatasetID, Route: "diba_cido", Options: []Request{q}, Metadata: meta, MetadataSource: expandedReceipt(dibaCatalog, meta)}
	endpoint := base + "?filter%5BidAmbit%5D=70&sort=-maxDataPublicacioDocument&page%5Blimit%5D=100&page%5Boffset%5D=0"
	raw := []byte(`{"meta":{"totalResourceCount":1},"data":[{"id":"100","attributes":{"idAmbit":70,"day":"2025-04-02"}}]}`)
	out, err := ReplayExpanded(t.Context(), s, q, expandedReceipt(endpoint, raw), raw)
	if err != nil || len(out.Rows) != 1 || len(out.Rows[0]) != 1 || out.Rows[0]["day"] != "2025-04-02" ||
		out.Total == nil || *out.Total != 1 || out.More || out.Sources[0].Extract != nil {
		t.Fatal(out, err)
	}
}

func TestExpandedGuards(t *testing.T) {
	noRead := func(context.Context, string) (payload, error) {
		t.Fatal("read an endpoint with an invalid request")
		return payload{}, nil
	}
	for i, change := range []func(*Seed, *Request){
		func(_ *Seed, q *Request) { q.Limit = 501 },
		func(_ *Seed, q *Request) { q.Limit = 0 },
		func(_ *Seed, q *Request) { q.Offset = 10001 },
		func(_ *Seed, q *Request) { q.Columns = nil },
		func(_ *Seed, q *Request) { q.Columns = []string{"dia", "dia"} },
		func(_ *Seed, q *Request) { q.Columns = []string{"other"} },
		func(_ *Seed, q *Request) { q.Filters = map[string]string{"unused": "2025-04-01"} },
		func(_ *Seed, q *Request) { q.Columns = nil; q.GroupBy = "dia" },
		func(s *Seed, _ *Request) { s.Options = nil },
		func(s *Seed, _ *Request) { s.MetadataSource.URL = "https://example.com" },
		func(s *Seed, _ *Request) { s.Route = "ckan_datastore" },
		func(s *Seed, _ *Request) { s.DatasetID = "efgh-5678" },
	} {
		s, q := expandedSocrata()
		change(&s, &q)
		if _, _, err := expanded(t.Context(), s, q, noRead); err == nil {
			t.Fatalf("accepted invalid request %d", i)
		}
	}
	s, q := expandedSocrata()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := expanded(ctx, s, q, noRead); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestExpandedReceipts(t *testing.T) {
	s, q := expandedSocrata()
	raw := []byte("[]")
	endpoint := sodaBase + "/resource/abcd-1234.json?%24limit=501&%24offset=0&%24order=%3Aid&%24select=dia"
	src := expandedReceipt(endpoint, raw)
	out, err := ReplayExpanded(t.Context(), s, q, src, raw)
	if err != nil || len(out.Rows) != 0 || out.More || out.Total != nil {
		t.Fatal(out, err)
	}
	for i, change := range []func(*Source){
		func(src *Source) { src.Bytes++ },
		func(src *Source) { src.SHA256 = snapshot.Hash([]byte("x")) },
		func(src *Source) { src.AccessDate = "" },
		func(src *Source) { src.URL += "&unbound=1" },
		func(src *Source) { src.ResolvedURL = src.URL },
		func(src *Source) { src.Extract = &Extract{} },
	} {
		bad := src
		change(&bad)
		if _, err := ReplayExpanded(t.Context(), s, q, bad, raw); err == nil {
			t.Fatalf("accepted invalid receipt %d", i)
		}
	}
	_, err = ReplayExpanded(t.Context(), s, q, src, make([]byte, maxResponse+1))
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != "budget_exceeded" {
		t.Fatal(err)
	}
}
