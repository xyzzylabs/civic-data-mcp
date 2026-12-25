package portals

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestPortalFileRows(t *testing.T) {
	q := Request{Limit: 1, Filters: map[string]string{"code": "01"}, Columns: []string{"name"}}
	for _, tc := range []struct{ file, raw string }{
		{"CSV", "\xef\xbb\xbfcode;name\n01;Mataró\n02;Other\n01;Vic\n"},
		{"CSV", "code,name\r\n01,Matar\xf3\r\n01,Vic\r\n"},
		{"JSON", `[{"name":"Mataró","code":"01"},{"code":null},{"name":"Vic","code":"01"}]`},
		{"GeoJSON", `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"Mataró","code":"01"}},{"type":"Feature","properties":{"code":"01","name":"Vic"}}]}`},
	} {
		out, err := fileRows([]byte(tc.raw), tc.file, q)
		if err != nil || !out.More || *out.Total != 2 || len(out.Rows) != 1 || len(out.Rows[0]) != 1 || out.Rows[0]["name"] != "Mataró" {
			t.Fatal(out, err)
		}
		q2 := q
		q2.Offset = 1
		out, err = fileRows([]byte(tc.raw), tc.file, q2)
		if err != nil || out.More || out.Rows[0]["name"] != "Vic" {
			t.Fatal(out, err)
		}
	}
	for _, raw := range []string{"<html>bad,ok", "code,code\n01,02\n", "code;name\n01;abc;xx\n", "a,b\nxx,\x81\n", "broken"} {
		if _, err := fileRows([]byte(raw), "csv", Request{Limit: 1}); err == nil {
			t.Fatal("accepted invalid CSV")
		}
	}
	for _, raw := range []string{`[{"a":1,"a":2}]`, `[null]`, `{"error":"unknown"}`, `[1,2]`} {
		if _, err := fileRows([]byte(raw), "json", Request{Limit: 1}); err == nil {
			t.Fatal("accepted invalid JSON")
		}
	}
}

func TestPortalBoundary(t *testing.T) {
	for _, raw := range []string{"http://" + socrataHost, "https://localhost/", "https://user@" + socrataHost + "/", "https://" + socrataHost + ":8443/x", sodaBase + "/../x", sodaBase + "/%2e%2e/x", sodaBase + "/x#hidden", "https://api.idescat.cat/taules/v2"} {
		if permitted("generalitat", raw) {
			t.Fatal(raw)
		}
	}
	for _, q := range []Request{
		{Portal: "generalitat", DatasetID: "abcd-1234", Offset: 10001},
		{Portal: "generalitat", DatasetID: "abcd-1234", GroupBy: "any,count(*)"},
		{Portal: "idescat", DatasetID: "abc/../abc"},
		{Portal: "diba", DatasetID: "abc", Columns: []string{"x", "x"}},
		{Portal: "reus", DatasetID: "abc", Filters: map[string]string{"x": "\n"}},
		{Portal: "generalitat", DatasetID: "abcd-1234", ResourceID: "xyz"},
		{Portal: "barcelona", DatasetID: "foo", GroupBy: "foo"},
	} {
		_, _, err := execute(t.Context(), "query", q, func(context.Context, string) (payload, error) { t.Fatal("network request"); return payload{}, nil })
		if err == nil {
			t.Fatal(q)
		}
	}
}

const sodaMeta = `{"id":"abcd-1234","name":"Counts","assetType":"dataset","columns":[{"fieldName":"any","dataTypeName":"number"},{"fieldName":"city","dataTypeName":"text"}]}`

func sodaReader(t *testing.T, rows, total string) reader {
	t.Helper()
	return func(_ context.Context, raw string) (payload, error) {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		b := []byte(rows)
		if u.Path == "/api/views/abcd-1234.json" {
			b = []byte(sodaMeta)
		} else if u.Path != "/resource/abcd-1234.json" {
			t.Fatal("unexpected network target", raw)
		} else if u.Query().Get("$select") == "count(*) as civic_count" {
			b = []byte(total)
		}
		return payload{Source{URL: raw, AccessDate: "2026-12-23", SHA256: snapshot.Hash(b), Bytes: len(b)}, b}, nil
	}
}

func TestPortalCaptureIntegrity(t *testing.T) {
	store := t.TempDir()
	q := Request{Portal: "generalitat", DatasetID: "abcd-1234", GroupBy: "any", Limit: 3}
	rows := `[{"any":"2024","civic_count":"2"},{"civic_count":"1"}]`
	total := `[{"civic_count":"3"}]`
	out, in, err := execute(t.Context(), "query", q, sodaReader(t, rows, total))
	if err != nil || len(in) != 3 || *out.MatchedRecords != 3 || out.More || len(out.Rows) != 2 {
		t.Fatal(out, err)
	}
	saved, err := save(store, out, in)
	if err != nil || saved.CaptureID == "" {
		t.Fatal(err)
	}
	again, err := save(store, out, in)
	if err != nil || !reflect.DeepEqual(saved, again) {
		t.Fatal("cache mismatch", err)
	}
	name := filepath.Join(store, pages, saved.CaptureID+".json")
	if err := os.Chmod(name, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Replay(t.Context(), store, Lookup{saved.CaptureID}); err == nil {
		t.Fatal("substituted bytes accepted")
	}
	if _, err := save(store, out, in); err == nil {
		t.Fatal("overwrote a corrupt capture")
	}
	in[0].SHA256 = strings.Repeat("0", 64)
	altered, _ := json.Marshal(capture{version, out.Request, in, resultHash(out)})
	id := snapshot.Hash(altered)
	if err := os.WriteFile(filepath.Join(store, pages, id+".json"), altered, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Replay(t.Context(), store, Lookup{id}); err == nil {
		t.Fatal("accepted discordant input digest")
	}
	for _, bad := range []string{`[{"any":1,"civic_count":"4"}]`, `[{"any":1,"civic_count":"1"}]`, `[{"any":1,"civic_count":"2"},{"any":1,"civic_count":"1"}]`, `[{}]`} {
		if _, _, err := execute(t.Context(), "query", q, sodaReader(t, bad, total)); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestSocrataPaging(t *testing.T) {
	q := Request{Portal: "generalitat", DatasetID: "abcd-1234", Limit: 1, Offset: 1, Columns: []string{"any"}, Filters: map[string]string{"city": "O'Brien&$limit=8"}}
	got, in, err := execute(t.Context(), "query", q, sodaReader(t, `[{"any":"2024"},{"any":"2025"}]`, ""))
	if err != nil || !got.More || *got.NextOffset != 2 || len(got.Rows) != 1 {
		t.Fatal(got, err)
	}
	u, _ := url.Parse(in[1].URL)
	if u.Query().Get("$limit") != "2" || u.Query().Get("city") != q.Filters["city"] || u.Query().Get("$select") != "any" || u.Query().Get("$order") != ":id" {
		t.Fatal(u)
	}
	desc, _, err := execute(t.Context(), "describe", Request{Portal: q.Portal, DatasetID: q.DatasetID, Limit: 1}, sodaReader(t, "", ""))
	if err != nil || !desc.More || *desc.Total != 2 || len(desc.Datasets[0].Fields) != 1 {
		t.Fatal(desc, err)
	}
	for _, rows := range []string{`[{"wrong":"x"}]`, `[{"any":1,"any":2}]`, `null`, `[{}, {}, {}]`} {
		if _, _, err := execute(t.Context(), "query", q, sodaReader(t, rows, "")); err == nil {
			t.Fatal(rows)
		}
	}
	search, err := sodaSearch(t.Context(), Request{Limit: 2}, func(context.Context, string) ([]byte, error) {
		return []byte(`{"resultSetSize":1,"results":[{"resource":{"type":"dataset","name":"Rows","id":"abcd-1234"},"metadata":{"domain":"analisi.transparenciacatalunya.cat"}}]}`), nil
	})
	if err != nil || len(search.Datasets) != 1 || search.Datasets[0].ID != q.DatasetID {
		t.Fatal(search, err)
	}
}
