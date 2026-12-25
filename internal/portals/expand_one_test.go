package portals

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func onePageSeed(t *testing.T, root string, ckan bool) Attempt {
	t.Helper()
	s, _ := expandedSocrata()
	raw := []byte(`[{"dia":"2025-04-01","unused":"X"}]`)
	if ckan {
		q := Request{Portal: "aoc", DatasetID: ckanPID, ResourceID: ckanRID, Limit: 1}
		catalog := ckanSites[q.Portal] + "/api/3/action/package_search?rows=1000&sort=name%20asc"
		s = Seed{Portal: q.Portal, DatasetID: q.DatasetID, Route: "ckan_datastore", Metadata: ckanSuccess(ckanFixture(ckanDS)), MetadataSource: expandedReceipt(catalog, []byte("bulk")), Options: []Request{q}}
		raw = historyCKANBody(ckanRID, 0, 3, 1)
	}
	a := probe(t.Context(), root, s, s.Options[0], func(_ context.Context, u string) (payload, error) {
		return payload{expandedReceipt(u, raw), raw}, nil
	})
	if a.Code != "sampled" {
		t.Fatal(a)
	}
	return a
}

func TestExpandOneSocrata(t *testing.T) {
	root := t.TempDir()
	a := onePageSeed(t, root, false)
	page := ExpansionPage{Columns: []string{"dia", "unused"}, Limit: 1, Offset: 23, Filters: map[string]string{"unused": "A&B"}}
	dry, err := new(Engine).ExpandOne(t.Context(), root, a.CaptureID, page, false)
	if err != nil || !dry.DryRun || dry.Receipt != nil || dry.SampleID != "" || dry.CaptureID != a.CaptureID || dry.Request.DatasetID != a.Request.DatasetID || !reflect.DeepEqual(dry.MetadataSource, a.Sources[0]) {
		t.Fatal(dry, err)
	}
	if _, err := os.Stat(filepath.Join(root, sampleDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview installed a sample", err)
	}
	u, err := url.Parse(dry.URL)
	if err != nil || u.Query().Get("$limit") != "2" || u.Query().Get("$offset") != "23" || u.Query().Get("$select") != "dia,unused" || u.Query().Get("unused") != "A&B" {
		t.Fatal(dry.URL, err)
	}
	calls := 0
	body := []byte(`[{"dia":"2025-04-01","unused":"A&B"},{"dia":"2025-04-02","unused":"A&B"}]`)
	o, err := expandOne(t.Context(), root, a.CaptureID, page, func(_ context.Context, u string) (payload, error) {
		calls++
		if u != dry.URL {
			t.Fatalf("URL changed from preview: %s", u)
		}
		return payload{expandedReceipt(u, body), body}, nil
	})
	if err != nil || calls != 1 || o.DryRun || !o.More || o.Rows != 1 || o.SampleID == "" || o.Receipt == nil || !reflect.DeepEqual(*o.Receipt, expandedReceipt(dry.URL, body)) {
		t.Fatal(calls, o, err)
	}
	got, err := ReadSample(t.Context(), root, o.SampleID)
	if err != nil || len(got.Rows) != 1 || got.Rows[0]["dia"] != "2025-04-01" || !reflect.DeepEqual(got.Request, dry.Request) || !reflect.DeepEqual(got.Sources[0], dry.MetadataSource) || got.Datasets[0].Title != "Rows" {
		t.Fatal(got, err)
	}
	for _, data := range []string{`[{"unused":"other"}]`, `[{}]`, `[{"unused":null}]`, `[{"unused":"A&B"},{"unused":"other"}]`, `[{"unused":["A&B"]}]`} {
		b := []byte(data)
		if _, err := expandOne(t.Context(), root, a.CaptureID, page, func(_ context.Context, u string) (payload, error) { return payload{expandedReceipt(u, b), b}, nil }); err == nil {
			t.Fatalf("accepted ignored filter: %s", data)
		}
	}
}

func TestExpandOneCKAN(t *testing.T) {
	root := t.TempDir()
	a := onePageSeed(t, root, true)
	page := ExpansionPage{Columns: []string{"lat", "lon"}, Filters: map[string]string{"day": "2025-01-01"}, Limit: 1, Offset: 2}
	raw := historyCKANBody(ckanRID, 2, 3, 3)
	read := func(_ context.Context, s string) (payload, error) {
		u, err := url.Parse(s)
		if err != nil || u.Query().Get("filters") != `{"day":"2025-01-01"}` || u.Query().Get("resource_id") != ckanRID || u.Query().Get("offset") != "2" {
			t.Fatal(s, err)
		}
		return payload{expandedReceipt(s, raw), raw}, nil
	}
	o, err := expandOne(t.Context(), root, a.CaptureID, page, read)
	if err != nil || o.More || o.Rows != 1 || o.SampleID == "" || o.Request.ResourceID != ckanRID {
		t.Fatal(o, err)
	}
	p, err := ReadSample(t.Context(), root, o.SampleID)
	if err != nil || len(p.Rows[0]) != 2 || p.Request.Filters["day"] != "2025-01-01" || p.Datasets[0].Publisher != "Weather office" || p.Datasets[0].License != "test" || !reflect.DeepEqual(p.Sources[0], a.Sources[0]) {
		t.Fatal(p, err)
	}
	raw = []byte(strings.Replace(string(raw), "2025-01-01", "2025-01-02", 1))
	if _, err := expandOne(t.Context(), root, a.CaptureID, page, read); err == nil {
		t.Fatal("ignored CKAN filter accepted")
	}
}

func TestExpandOneGuards(t *testing.T) {
	root := t.TempDir()
	a := onePageSeed(t, root, true)
	rejectRead := func(context.Context, string) (payload, error) {
		t.Fatal("invalid request reached network reader")
		return payload{}, nil
	}
	for _, page := range []ExpansionPage{
		{Limit: 1}, {Columns: []string{"day"}}, {Columns: []string{"day"}, Limit: 501}, {Columns: []string{"day"}, Limit: 1, Offset: 10001},
		{Columns: []string{"unknown"}, Limit: 1}, {Columns: []string{"day"}, Limit: 1, Filters: map[string]string{"unknown": "bogus"}},
	} {
		if _, err := expandOne(t.Context(), root, a.CaptureID, page, rejectRead); err == nil {
			t.Fatal(page)
		}
	}
	file := filepath.Join(root, pages, a.CaptureID+".json")
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a.CaptureID, "../" + a.CaptureID} {
		if _, err := expandOne(t.Context(), root, id, ExpansionPage{Columns: []string{"day"}, Limit: 1}, rejectRead); err == nil {
			t.Fatal("tampered capture accepted")
		}
	}
}
