package portals

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const odsTestEntry = `{"dataset_id":"stops","has_records":true,"data_visible":true,
"metas":{"default":{"title":"Estacions","title_es":"Estaciones","publisher":"FGC","license":"CC BY","modified":"2025-03-01"}},
"fields":[{"name":"stop_name","type":"text"},{"name":"count","type":"int"},{"name":"geo","type":"geo_shape"}]}`
const odsTestBase = "https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/stops"

func odsTestInput(raw, text string) payload {
	b := []byte(text)
	return payload{Source{URL: raw, AccessDate: "2026-12-23", Bytes: len(b), SHA256: snapshot.Hash(b)}, b}
}

func TestODSCatalog(t *testing.T) {
	if ODSCatalogURL("evil.org", 0) != "" || ODSCatalogURL("fgc", 1) != "" || ODSCatalogURL("fgc", -100) != "" || ODSCatalogURL("fgc", 10000) != "" {
		t.Fatal("accepted invalid discovery URL")
	}
	const meta = `{"dataset_id":"notices","has_records":false,"data_visible":true,"fields":[],"metas":{"default":{"title":"Avisos"}}}`
	page := `{"total_count":2,"results":[` + odsTestEntry + "," + meta + "]}"
	src := odsTestInput(ODSCatalogURL("fgc", 0), page)
	ds, n, err := ODSCatalogPage("fgc", 0, src.Data)
	if err != nil || n != 2 || len(ds) != 2 || len(ds[0].Fields) != 3 || ds[0].License != "CC BY" || ds[1].Resources[0].Mode != "ods_metadata" {
		t.Fatal(ds, err)
	}
	for _, bad := range []string{
		strings.Replace(page, meta, odsTestEntry, 1), strings.Replace(page, "stops", "../other", 1),
		strings.Replace(page, "stop_name", "geo", 1), strings.Replace(page, `"total_count":2`, `"total_count":3`, 1),
		`{"results":[]}`, `{"total_count":0,"results":null}`, `{"total_count":0,"results":[],"results":[]}`,
	} {
		if _, _, err := ODSCatalogPage("fgc", 0, []byte(bad)); err == nil {
			t.Fatal("accepted invalid discovery", bad)
		}
	}
	read := func(_ context.Context, raw string) (payload, error) {
		if raw == src.URL {
			return src, nil
		}
		if raw == odsTestBase {
			return odsTestInput(raw, odsTestEntry), nil
		}
		if strings.HasSuffix(raw, "/notices") {
			return odsTestInput(raw, meta), nil
		}
		t.Fatalf("unexpected URL %s", raw)
		return payload{}, nil
	}
	r, _, err := execute(t.Context(), "search", Request{Portal: "fgc", Query: "ESTACIONES"}, read)
	if err != nil || *r.Total != 1 || r.Datasets[0].ID != "stops" || len(r.Datasets[0].Fields) != 0 {
		t.Fatal(r, err)
	}
	r, _, err = execute(t.Context(), "describe", Request{Portal: "fgc", DatasetID: "stops", Offset: 1, Limit: 1}, read)
	if err != nil || *r.Total != 3 || *r.NextOffset != 2 || r.Datasets[0].Fields[0].Name != "count" {
		t.Fatal(r, err)
	}
	if _, _, err = execute(t.Context(), "query", Request{Portal: "fgc", DatasetID: "notices"}, read); err == nil {
		t.Fatal("queried metadata-only dataset")
	}
}

func TestODSPageContinuity(t *testing.T) {
	entries := make([]string, odsBatch)
	for i := range entries {
		entries[i] = strings.Replace(odsTestEntry, "stops", fmt.Sprintf("stops_%03d", i), 1)
	}
	first := `{"total_count":101,"results":[` + strings.Join(entries, ",") + "]}"
	q := Request{Portal: "sncf", Offset: 100, Limit: 1}
	last := strings.Replace(odsTestEntry, "stops", "stops_100", 1)
	for _, tail := range []string{last, entries[0], last + "," + last} {
		r, _, err := execute(t.Context(), "search", q, func(_ context.Context, raw string) (payload, error) {
			if raw == ODSCatalogURL("sncf", 0) {
				return odsTestInput(raw, first), nil
			}
			if raw != ODSCatalogURL("sncf", 100) {
				t.Fatal(raw)
			}
			return odsTestInput(raw, `{"total_count":101,"results":[`+tail+"]}"), nil
		})
		if tail == last {
			if err != nil || r.More || *r.Total != 101 || r.Datasets[0].ID != "stops_100" {
				t.Fatal(r, err)
			}
		} else if err == nil {
			t.Fatal("accepted repeated or inconsistent second page")
		}
	}
}

func TestODSProbeReplay(t *testing.T) {
	page := odsTestInput(ODSCatalogURL("fgc", 0), `{"total_count":1,"results":[`+odsTestEntry+"]}")
	seeds, n, err := DiscoveryPage("fgc", 0, page.Source, page.Data)
	if err != nil || n != 1 || len(seeds[0].Options) != 3 || !slices.Equal(seeds[0].Options[2].Columns, []string{"stop_name", "count"}) {
		t.Fatal(seeds, err)
	}
	s := seeds[0]
	q := Request{Portal: "fgc", DatasetID: "stops", Limit: 1, Offset: 1, Columns: []string{"geo"}, Filters: map[string]string{"stop_name": "L'Hospitalet&limit=2", "count": "10"}}
	store := t.TempDir()
	a := probe(t.Context(), store, s, q, func(_ context.Context, raw string) (payload, error) {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		v := u.Query()
		if u.Path != odsPath+"/stops/records" || v.Get("limit") != "1" || v.Get("offset") != "1" ||
			v.Get("select") != "geo,`count`,stop_name" || v.Get("where") != "`count`=10 AND stop_name=\"L'Hospitalet&limit=2\"" {
			t.Fatal(raw)
		}
		return odsTestInput(raw, `{"total_count":3,"results":[{"geo":{"type":"Point","coordinates":[2,41]},"stop_name":"L'Hospitalet&limit=2","count":10}]}`), nil
	})
	if a.Code != "sampled" || len(a.Sources) != 2 || !s.MatchesSource(a.Sources[0]) {
		t.Fatal(a)
	}
	r, err := Replay(t.Context(), store, Lookup{ID: a.CaptureID})
	if err != nil || !r.More || *r.NextOffset != 2 || *r.Total != 3 || len(r.Rows[0]) != 1 || r.Rows[0]["geo"] == nil {
		t.Fatal(r, err)
	}
	input := payload{a.Sources[0], s.Metadata}
	for _, bad := range []string{ODSCatalogURL("sncf", 0), page.URL + "&x=1", strings.Replace(page.URL, "offset=0", "offset=1", 1)} {
		input.URL = bad
		if validInputPayload(q, odsTestBase, input, true) {
			t.Fatal("accepted unbound catalogue source", bad)
		}
	}
}

func TestODSInvalidQueries(t *testing.T) {
	stop := func(_ context.Context, raw string) (payload, error) {
		if raw != odsTestBase {
			t.Fatal("unexpected data request", raw)
		}
		return odsTestInput(raw, odsTestEntry), nil
	}
	for _, q := range []Request{
		{DatasetID: "../stops"}, {DatasetID: "stops", ResourceID: "other"}, {DatasetID: "stops", Offset: 9999, Limit: 2},
		{DatasetID: "stops", Columns: []string{"stop_name,geo"}}, {DatasetID: "stops", Filters: map[string]string{"count": "1 OR 1=1"}},
		{DatasetID: "stops", Filters: map[string]string{"stop_name": `x" OR TRUE`}}, {DatasetID: "stops", Filters: map[string]string{"geo": "A"}},
	} {
		q.Portal = "fgc"
		if _, _, err := execute(t.Context(), "query", q, stop); err == nil {
			t.Fatal("unsafe request", q)
		}
	}
	q := Request{Portal: "fgc", DatasetID: "stops", Limit: 1, Columns: []string{"count"}, Filters: map[string]string{"count": "10"}}
	for _, bad := range []string{`{"total_count":1,"results":[]}`, `{"total_count":0,"results":[{"count":10}]}`,
		`{"total_count":1,"results":[null]}`, `{"total_count":1,"results":[{"count":11}]}`,
		`{"total_count":1,"results":[{"count":10,"count":10}]}`, `{"total_count":1,"results":[{"other":10}]}`} {
		_, _, err := execute(t.Context(), "query", q, func(_ context.Context, raw string) (payload, error) {
			if raw == odsTestBase {
				return stop(t.Context(), raw)
			}
			return odsTestInput(raw, bad), nil
		})
		if err == nil {
			t.Fatal("accepted invalid rows", bad)
		}
	}
}

func TestODSTypedFilters(t *testing.T) {
	fields := []Field{{Name: "2022", Type: "double"}, {Name: "day", Type: "date"}, {Name: "alert_date", Type: "datetime"}, {Name: "active", Type: "boolean"}}
	q := Request{Columns: []string{"2022"}, Filters: map[string]string{"day": "2025-12-04", "alert_date": "2026-12-23T07:00:00+00:00", "active": "false", "2022": "0.25"}}
	p, err := odsParams(fields, q)
	if err != nil || p.Get("select") != "`2022`,active,alert_date,`day`" ||
		p.Get("where") != "`2022`=0.25 AND active=false AND alert_date=date'2026-12-23T07:00:00+00:00' AND `day`=date'2025-12-04'" || q.Columns[0] != "2022" {
		t.Fatal(p, err)
	}
	if !odsEqual("datetime", "2026-12-23T08:00:00+01:00", q.Filters["alert_date"]) || !odsEqual("double", json.Number("0.250"), "0.25") || !odsEqual("boolean", false, "false") {
		t.Fatal("typed filter mismatch")
	}
	for kind, bad := range map[string]string{"boolean": "1", "int": "1.0", "double": "NaN", "date": "2025-01-00", "datetime": "2025-01-01", "file": "x"} {
		if _, ok := odsLiteral(kind, bad); ok {
			t.Fatal(kind, bad)
		}
	}
}
