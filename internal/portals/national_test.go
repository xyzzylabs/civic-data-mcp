package portals

import (
	"context"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func nationalFixture(data string) reader {
	return func(_ context.Context, raw string) (payload, error) {
		b := []byte(data)
		return payload{Source{URL: raw, AccessDate: "2026-12-23", Bytes: len(b), SHA256: snapshot.Hash(b)}, b}, nil
	}
}

func TestNationalCatalogueAndInputValidation(t *testing.T) {
	never := func(context.Context, string) (payload, error) {
		t.Fatal("unexpected network read")
		return payload{}, nil
	}
	for _, portal := range []string{"ine", "ree"} {
		entries := NationalDatasets(portal)
		if len(entries) < 2 {
			t.Fatal(portal)
		}
		seen := map[string]bool{}
		for _, d := range entries {
			out, _, err := execute(t.Context(), "describe", Request{Portal: portal, DatasetID: d.ID}, never)
			if err != nil || seen[d.ID] || out.Mode != "curated_catalog" || len(out.Datasets) != 1 || !reflect.DeepEqual(d, out.Datasets[0]) || !permitted(portal, d.URL) {
				t.Fatal(d.ID, err)
			}
			seen[d.ID] = true
		}
		out, _, err := execute(t.Context(), "search", Request{Portal: portal, Query: "Cataluna", Limit: 1, Offset: 1}, never)
		if err != nil || len(out.Datasets) != 1 || out.Datasets[0].ID != entries[1].ID || *out.Total != len(entries) || !out.More || *out.NextOffset != 2 {
			t.Fatal(out, err)
		}
	}
	for _, q := range []Request{
		{Portal: "ine", DatasetID: "999999"},
		{Portal: "ine", DatasetID: "24078", Filters: map[string]string{"nult": "0"}},
		{Portal: "ine", DatasetID: "24078", Filters: map[string]string{"nult": "13"}},
		{Portal: "ine", DatasetID: "24078", Filters: map[string]string{"tv": "70:9005"}},
		{Portal: "ree", DatasetID: "dem1", ResourceID: "anything"},
		{Portal: "ree", DatasetID: "dem1", Filters: map[string]string{"year": "2014"}},
		{Portal: "ree", DatasetID: "dem1", Filters: map[string]string{"year": "2025&geo_ids=1"}},
		{Portal: "ree", DatasetID: "dem1", Columns: []string{"unknown"}},
	} {
		if _, _, err := execute(t.Context(), "query", q, never); err == nil {
			t.Fatal(q)
		}
	}
}

const ineTestSeries = `{"COD":"IPC123","Nombre":"Cataluña. Índice.","Unidad":{"Nombre":"Índice"},"Escala":{"Factor":"1E3"},
"MetaData":[{"Variable":{"Id":70},"Id":9005,"Codigo":"09"}],
"Data":[{"Fecha":"2025-04-01T00:00:00.000+02:00","Anyo":2025,"Periodo":{"Nombre":"M04"},"TipoDato":{"Nombre":"Provisional"},"Valor":null},
{"Fecha":"2025-03-01T00:00:00.000+01:00","Anyo":2025,"Periodo":{"Nombre":"M03"},"TipoDato":{"Nombre":"Definitivo"},"Valor":0}]}`

func TestNationalINERegionWindowAndReplay(t *testing.T) {
	q := Request{Portal: "ine", DatasetID: "24078", Filters: map[string]string{"nult": "2"}, Limit: 1}
	good := "[" + ineTestSeries + "]"
	r, inputs, err := execute(t.Context(), "query", q, nationalFixture(good))
	if err != nil || len(inputs) != 1 || *r.Total != 2 || !r.More || r.Rows[0]["date"] != "2025-04-01" || r.Rows[0]["value"] != nil || r.Rows[0]["scale_factor"] != "1E3" {
		t.Fatal(r, err)
	}
	u, _ := url.Parse(inputs[0].URL)
	if u.Query().Get("tv") != "70:9005" || u.Query().Get("nult") != "2" || r.Request.Filters["nult"] != "2" || r.Datasets[0].URL != u.String() {
		t.Fatal(r)
	}
	store := t.TempDir()
	saved, err := save(store, r, inputs)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := Replay(t.Context(), store, Lookup{saved.CaptureID})
	if err != nil || !reflect.DeepEqual(saved, replay) {
		t.Fatal(replay, err)
	}
	q.Filters["value"] = "0"
	q.Columns = []string{"date"}
	r, _, err = execute(t.Context(), "query", q, nationalFixture(good))
	if err != nil || *r.Total != 1 || len(r.Rows[0]) != 1 || r.Rows[0]["date"] != "2025-03-01" {
		t.Fatal(r, err)
	}
	for _, b := range []string{
		strings.Replace(good, "9005", "9006", 1),
		strings.Replace(good, `"09"`, `"08"`, 1),
		strings.Replace(good, `"Valor":null`, `"Value":null`, 1),
		strings.Replace(good, "03-01", "04-01", 1),
		"[" + ineTestSeries + "," + ineTestSeries + "]",
	} {
		if _, _, err := execute(t.Context(), "query", q, nationalFixture(b)); err == nil {
			t.Fatal("accepted invalid INE series", b)
		}
	}
}

const reeTestSeries = `{"id":"10330","groupId":"Renovable","attributes":{"title":"Hidráulica","values":[
{"value":100.5,"percentage":0.2,"datetime":"2024-01-01T00:00:00+01:00"},
{"value":75.5,"percentage":0.3,"datetime":"2024-04-01T00:00:00+02:00"}]}}`

func TestNationalREEMonthsAndBalanceGroups(t *testing.T) {
	q := Request{Portal: "ree", DatasetID: "bal1", Filters: map[string]string{"year": "2024", "series_id": "10330"}}
	b := `{"data":{"id":"bal1","attributes":{"title":"Balance"}},"included":[{"id":"Renovable","attributes":{"content":[` + reeTestSeries + `]}}]}`
	r, in, err := execute(t.Context(), "query", q, nationalFixture(b))
	if err != nil || *r.Total != 2 || r.Rows[1]["date"] != "2024-04-01" || r.Rows[1]["percentage"] != 0.3 || r.Rows[1]["group_id"] != "Renovable" {
		t.Fatal(r, err)
	}
	u, _ := url.Parse(in[0].URL)
	if u.Query().Get("geo_ids") != "9" || u.Query().Get("geo_limit") != "ccaa" || u.Query().Get("start_date") != "2024-01-01T00:00" || u.Query().Get("time_trunc") != "month" {
		t.Fatal(u)
	}
	for _, bad := range []string{
		strings.Replace(b, "bal1", "gen3", 1), strings.Replace(b, "Renovable", "wrong", 1),
		strings.Replace(b, "2024", "2023", 1), strings.Replace(b, "04-01", "01-01", 1),
		strings.Replace(b, `"value":75.5`, `"value":75.5,"value":0`, 1),
	} {
		if _, _, err := execute(t.Context(), "query", q, nationalFixture(bad)); err == nil {
			t.Fatal("accepted invalid widget", bad)
		}
	}
	q.DatasetID = "gen1"
	flat := `{"data":{"id":"gen1","attributes":{"title":"Generación"}},"included":[` + reeTestSeries + "]}"
	if out, _, err := execute(t.Context(), "query", q, nationalFixture(flat)); err != nil || *out.Total != 2 {
		t.Fatal(out, err)
	}
}
