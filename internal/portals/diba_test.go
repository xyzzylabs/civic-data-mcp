package portals

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const dibaTestID = "11111111-2222-3333-4444-555555555555"

func dibaFake(t *testing.T, items, data string, urlCheck string) Fetch {
	t.Helper()
	catalog := `{"dataset":[{"identifier":"` + dibaTestID + `","title":"L&#039;aigua","keyword":["water"],"publisher":{"name":"Portal"},"distribution":[` + items + `]}]}`
	return func(_ context.Context, raw string) ([]byte, error) {
		if raw == dibaCatalog {
			return []byte(catalog), nil
		}
		if raw != urlCheck {
			t.Fatalf("unexpected URL %q", raw)
		}
		return []byte(data), nil
	}
}

func TestDibaPortal(t *testing.T) {
	ctx := context.Background()
	const file = `{"format":"CSV","accessURL":"https://dadesobertes.diba.cat/sites/default/files/public/recursos/files/sample.csv"}`
	const other = `{"format":"JSON","accessURL":"https://example.com/elsewhere"}`
	f := dibaFake(t, other+","+file, "\xef\xbb\xbfmunicipi;ine\nA;012\nB;013\n", "https://dadesobertes.diba.cat/sites/default/files/public/recursos/files/sample.csv")
	r, err := diba(ctx, "search", Request{Query: "WATER", Limit: 1}, f)
	if err != nil || len(r.Datasets) != 1 || *r.Total != 1 || r.Datasets[0].Title != "L'aigua" || len(r.Datasets[0].Resources) != 2 {
		t.Fatal(r, err)
	}
	q := Request{DatasetID: dibaTestID, Limit: 1, Offset: 1}
	desc, err := diba(ctx, "describe", q, f)
	if err != nil || *desc.Total != 2 || desc.More || len(desc.Datasets[0].Resources) != 1 {
		t.Fatal(desc, err)
	}
	q.ResourceID = desc.Datasets[0].Resources[0].ID
	desc, err = diba(ctx, "describe", q, f)
	if err != nil || *desc.Total != 2 || len(desc.Rows) != 0 || desc.Datasets[0].Fields[0].Name != "ine" {
		t.Fatal(desc, err)
	}
	q.Offset = 0
	q.Filters = map[string]string{"ine": "013"}
	q.Columns = []string{"municipi"}
	page, err := diba(ctx, "query", q, f)
	if err != nil || *page.Total != 1 || len(page.Rows) != 1 || len(page.Rows[0]) != 1 || page.Rows[0]["municipi"] != "B" {
		t.Fatal(page, err)
	}
	q.ResourceID = r.Datasets[0].Resources[0].ID
	if _, err := diba(ctx, "query", q, f); err == nil {
		t.Fatal("external link was accepted")
	}
	q.ResourceID = ""
	f = dibaFake(t, file+`,{"format":"json","accessURL":"https://incendis.diba.cat/fitxers/DadesObertes/json/a.json"}`, "", "")
	if _, err := diba(ctx, "query", q, f); err == nil {
		t.Fatal("ambiguous request was accepted")
	}
}

func TestDibaREST(t *testing.T) {
	ctx := context.Background()
	const item = `{"format":"JSON","title":"Places","accessURL":"https://do.diba.cat/api/dataset/places/pag-ini/1/pag-fi/100/format/json"}`
	q := Request{DatasetID: dibaTestID, Filters: map[string]string{"name": "Pau A", "code": "010"}, Columns: []string{"code"}, Offset: 2, Limit: 1}
	const endpoint = dibaREST + "places/camp-code/010/camp-name/Pau%20A/pag-ini/3/pag-fi/3/format/json"
	const body = `{"machinename":"places","entitats":4,"elements":[{"name":"Pau A","code":"010"}]}`
	p, err := diba(ctx, "query", q, dibaFake(t, item, body, endpoint))
	if err != nil || p.Mode != "diba_rest" || *p.Total != 4 || !p.More || len(p.Rows) != 1 || p.Rows[0]["code"] != "010" || len(p.Rows[0]) != 1 {
		t.Fatal(p, err)
	}
	for _, bad := range []string{
		strings.Replace(body, "places", "other", 1), strings.Replace(body, "010", "011", 1), strings.Replace(body, ":4", ":1", 1), strings.Replace(body, ":4", ":4,\"entitats\":4", 1),
	} {
		if _, err := diba(ctx, "query", q, dibaFake(t, item, bad, endpoint)); err == nil {
			t.Fatal(bad)
		}
	}
	q.Filters["name"] = "A/pag-fi/10000"
	if _, err := diba(ctx, "query", q, dibaFake(t, item, body, "")); err == nil {
		t.Fatal("accepted a path control in an exact filter")
	}
}

func TestDibaCIDOAndGIS(t *testing.T) {
	ctx := context.Background()
	const base = "https://api.diba.cat/dadesobertes/cido/v1/convenis"
	const cido = `{"format":"JSON","accessURL":"` + base + `?filter[idAmbit]=70&amp;sort=-maxDataPublicacioDocument"}`
	const page = `{"meta":{"totalResourceCount":2},"data":[{"id":"100","attributes":{"idAmbit":70}}]}`
	q := Request{DatasetID: dibaTestID, Offset: 1, Limit: 1}
	out, err := diba(ctx, "query", q, dibaFake(t, cido, page, base+"?filter%5BidAmbit%5D=70&sort=-maxDataPublicacioDocument&page%5Blimit%5D=1&page%5Boffset%5D=1"))
	if err != nil || len(out.Rows) != 1 || out.Rows[0]["_id"] != "100" || out.More || *out.Total != 2 {
		t.Fatal(out, err)
	}
	q.Filters = map[string]string{"a": "b"}
	if _, err := diba(ctx, "query", q, dibaFake(t, cido, page, "")); err == nil {
		t.Fatal("ignored custom CIDO filters")
	}
	const arc = "https://gissrv.diba.cat/arcgis/rest/services/A/B/MapServer/0/query"
	const item = `{"format":"JSON","accessURL":"` + arc + `?where=1%3D1&amp;outFields=*&amp;returnGeometry=true"}`
	const endpoint = arc + "?where=1%3D1&outFields=*&returnGeometry=false&f=json"
	q.Offset = 0
	for _, cut := range []bool{false, true} {
		body := fmt.Sprintf(`{"features":[{"attributes":{"a":"b"}}],"exceededTransferLimit":%v}`, cut)
		out, err := diba(ctx, "query", q, dibaFake(t, item, body, endpoint))
		if cut && err == nil || !cut && (err != nil || *out.Total != 1 || out.Rows[0]["a"] != "b") {
			t.Fatal(out, err)
		}
	}
	for _, raw := range []string{
		arc + "?where=1%3D1&outFields=*&objectIds=3", base + "?filter[x]=../&sort=-maxDataPublicacioDocument",
		"https://do.diba.cat/api/dataset/../admin/format/json", "https://incendis.diba.cat/fitxers/DadesObertes/json/demo.json?secret=123",
	} {
		if mode, _ := dibaRoute(raw, "JSON"); mode != "metadata" {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestDibaArcGISPartialPrefix(t *testing.T) {
	const arc = "https://gissrv.diba.cat/arcgis/rest/services/A/B/MapServer/0/query"
	const item = `{"format":"JSON","accessURL":"` + arc + `?where=1%3D1&amp;outFields=*"}`
	const endpoint = arc + "?where=1%3D1&outFields=*&returnGeometry=false&f=json"
	const body = `{"features":[{"attributes":{"id":"a","value":"x"}},{"attributes":{"id":"b","value":"y"}}],"exceededTransferLimit":true}`
	f := dibaFake(t, item, body, endpoint)
	read := func(ctx context.Context, raw string) (payload, error) {
		data, err := f(ctx, raw)
		return payload{Source: Source{URL: raw, AccessDate: "2026-12-23", SHA256: snapshot.Hash(data), Bytes: len(data)}, Data: data}, err
	}
	store := t.TempDir()
	q := Request{Portal: "diba", DatasetID: dibaTestID, Limit: 1, Columns: []string{"id"}}
	for i, want := range []string{"a", "b"} {
		q.Offset = i
		out, in, err := execute(t.Context(), "query", q, read)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := save(store, out, in)
		if err != nil {
			t.Fatal(err)
		}
		page, err := Replay(t.Context(), store, Lookup{ID: saved.CaptureID})
		if err != nil || page.Total != nil || !page.More || len(page.Rows) != 1 || len(page.Rows[0]) != 1 ||
			page.Rows[0]["id"] != want || !strings.Contains(page.Note, "first 2 features") ||
			len(page.Sources) != 2 || page.Sources[1].SHA256 != snapshot.Hash([]byte(body)) {
			t.Fatal(page, err)
		}
	}
	for _, q := range []Request{
		{DatasetID: dibaTestID, Limit: 1, Offset: 2},
		{DatasetID: dibaTestID, Limit: 2, Offset: 1},
		{DatasetID: dibaTestID, Limit: 1, Filters: map[string]string{"id": "a"}},
	} {
		_, err := diba(t.Context(), "query", q, f)
		if problem, ok := err.(*snapshot.Error); !ok || problem.Code != "budget_exceeded" {
			t.Fatal(q, err)
		}
	}
}

func TestDibaArcGISErrors(t *testing.T) {
	s := dibaSource{Resource: Resource{Mode: "diba_arcgis"}}
	for _, tc := range []struct{ body, code string }{
		{`{"error":{"code":404,"message":"Layer not found","details":[]}}`, "not_found"},
		{`{"error":{"code":429}}`, "rate_limited"},
		{`{"error":{"code":500}}`, "fetch_failed"},
		{`{"error":{},"features":[]}`, "schema_changed"},
		{`{"error":{"code":404},"features":[]}`, "schema_changed"},
		{`{"features":[],"exceededTransferLimit":null}`, "schema_changed"},
		{`{"features":[{"attributes":{"id":1}},{}],"exceededTransferLimit":true}`, "schema_changed"},
		{`{"features":[{"attributes":{"id":1}}],"exceededTransferLimit":true,"exceededTransferLimit":false}`, "schema_changed"},
	} {
		_, err := dibaRead(t.Context(), Request{Limit: 1}, s, func(context.Context, string) ([]byte, error) { return []byte(tc.body), nil })
		if problem, ok := err.(*snapshot.Error); !ok || problem.Code != tc.code {
			t.Fatal(tc.body, tc.code, err)
		}
	}
}

func TestDibaParticleMatrix(t *testing.T) {
	const id = "843b4678-a905-42eb-82dc-7317c85a60dc"
	const rid = "dcb927b589a531cbcc703e6f"
	const legacy = "Municipi;Matar\xa2 ;Matar\xa2\r\nEstaci\xa2;Cam\xa1 08121012;Cam\xa1 08121012\r\nPar\x85metre;PM2,5;PM10\r\n;;\r\n2018-01-01;;20\r\n2018-01-02;5;12\r\n"
	source := dibaSource{Resource: Resource{ID: rid, Format: "CSV", Mode: "csv"}, raw: dibaPMURL}
	if snapshot.Hash([]byte("CSV\n" + dibaPMURL))[:24] != rid {
		t.Fatal("unexpected distribution key")
	}
	q := Request{DatasetID: id, ResourceID: rid, Limit: 1}
	run := func(q Request, s dibaSource, b string) (Result, error) {
		t.Helper()
		return dibaRead(t.Context(), q, s, func(_ context.Context, raw string) ([]byte, error) { return []byte(b), nil })
	}
	unicode := strings.NewReplacer("\xa2", "ó", "\x85", "à", "\xa1", "í").Replace(legacy)
	for _, sample := range []string{legacy, unicode} {
		out, err := run(q, source, sample)
		if err != nil || !out.More || *out.Total != 2 || len(out.Rows) != 1 || out.Rows[0]["date"] != "2018-01-01" ||
			out.Rows[0]["station_08121012_PM2_5"] != "" || out.Rows[0]["station_08121012_PM10"] != "20" ||
			len(out.Datasets[0].Fields) != 3 || out.Datasets[0].Fields[1].Label != "Mataró · Camí 08121012 · PM2,5" ||
			strings.Contains(out.Note, "CP850") != (sample == legacy) {
			t.Fatal(out, err)
		}
	}
	filtered := q
	filtered.Filters = map[string]string{"date": "2018-01-02"}
	filtered.Columns = []string{"station_08121012_PM2_5"}
	out, err := run(filtered, source, legacy)
	if err != nil || out.More || *out.Total != 1 || len(out.Rows) != 1 || len(out.Rows[0]) != 1 || out.Rows[0]["station_08121012_PM2_5"] != "5" {
		t.Fatal(out, err)
	}
	for _, bad := range []string{
		strings.Replace(legacy, "\xa1", "\xa8", 1),
		strings.Replace(legacy, "2018-01-02", "2018-01-01", 1),
		strings.Replace(legacy, "2018-01-02", "2018-02-30", 1),
		strings.Replace(legacy, "PM10", "PM2,5", 1),
		strings.Replace(legacy, "08121012", "8121012", 1),
		strings.Replace(legacy, "\r\n;;", "\r\n;42;", 1),
		strings.Replace(legacy, "5;12", "5;12;13", 1),
	} {
		if _, err := run(q, source, bad); err == nil {
			t.Fatal("accepted malformed matrix")
		}
	}
	for i := 0; i < 3; i++ {
		query, s := q, source
		switch i {
		case 0:
			query.DatasetID = dibaTestID
		case 1:
			s.ID = "other"
		case 2:
			s.raw = "https://dadesobertes.diba.cat/sites/default/files/public/recursos/files/other.csv"
		}
		if _, err := run(query, s, unicode); err == nil {
			t.Fatal("applied dataset-specific decoder to a different source")
		}
	}
}
