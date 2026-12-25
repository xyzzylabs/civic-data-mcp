package sourcedir

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const source = "https://catalog.example.org/data/api/3/action/package_search?rows=100"

func TestFamilies(t *testing.T) {
	for _, test := range []struct{ url, doc, family, route, endpoint string }{
		{source, `{"success":true,"result":{"count":12,"results":[{"id":"a","resources":[{"url":"https://files.example.org/a"}]}]}}`, "ckan", "package_show", "https://catalog.example.org/data/api/3/action/package_show?id=a"},
		{source, `{"resultSetSize":1,"results":[{"permalink":"https://public.example.org/d/abcd-abcd","resource":{"type":"dataset","id":"abcd-abcd","name":"Rain"}}]}`, "socrata", "soda_candidate", "https://public.example.org/resource/abcd-abcd.json"},
		{"https://open.example.org/api/explore/v2.1/catalog/datasets", `{"total_count":1,"results":[{"dataset_id":"c","metas":{"default":{"title":"Air"}}}]}`, "opendatasoft", "records_candidate", "https://open.example.org/api/explore/v2.1/catalog/datasets/c/records"},
		{source, `{"dataset":[{"identifier":"r","distribution":[{"downloadURL":"https://data.example.org/r.csv"},{"accessURL":"https://data.example.org/api/r"}]}]}`, "dcat", "advertised_access", "https://data.example.org/api/r"},
		{source, `{"collections":[{"id":"rail","links":[{"rel":"items","href":"https://data.example.org/stations"}]}]}`, "ogc_collections", "advertised_items", "https://data.example.org/stations"},
		{source, `{"openapi":"3.1.0","servers":[{"url":"/v1"}],"paths":{"/stops":{"get":{"summary":"Stops"},"delete":{}},"/create":{"post":{}}}}`, "openapi", "get_operation", "https://catalog.example.org/v1/stops"},
		{source, `{"swagger":"2.0","schemes":["https"],"host":"a.example.org","basePath":"/v2","paths":{"/stats":{"get":{}}}}`, "openapi", "get_operation", "https://a.example.org/v2/stats"},
		{source, `{"dataset":[{"identifier":"x","distribution":[{"accessURL":"https://data.example.org/f?apikey=private"}]}]}`, "dcat", "metadata", ""},
	} {
		got, err := parse(test.url, []byte(test.doc))
		if err != nil || got.family != test.family || len(got.rows) != 1 || got.rows[0].Route != test.route || got.rows[0].Endpoint != test.endpoint {
			t.Fatalf("%s: %+v %v", test.family, got, err)
		}
	}
}
func TestRejectMalformedAndPrivate(t *testing.T) {
	for _, url := range []string{"http://data.example.org", "https://x:y@data.example.org/", "https://127.0.0.1/", "https://a.local", "https://foo.example.org/?Token=xyz", "https://foo.example.org:99/", "https://foo.example.org/a#token"} {
		if reference(url) != "" {
			t.Fatal("exposed unsafe link", url)
		}
		if _, err := Install(t.Context(), t.TempDir(), "", url, "", "", true); err == nil {
			t.Fatal("accepted unsafe URL")
		}
	}
	for _, raw := range []string{`{"data":[]}`, `{"collections":[{"id":"a"},{"id":"a"}]}`, `{"dataset":[],"dataset":[]}`, `{"openapi":"3","paths":{"//other.net":{"get":{}}}}`, `{"resultSetSize":1,"results":[{"id":"a"}]}`, `{"total_count":-1,"results":[]}`, `{"dataset":[{"identifier":"https://x.example.org/?token=y"}]}`} {
		if _, err := parse(source, []byte(raw)); err == nil {
			t.Fatal("accepted", raw)
		}
	}
}
func importFile(t *testing.T, root, raw, url string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "meta")
	if err := os.WriteFile(f, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(t.Context(), root, f, url, "2025-02-01", strings.Repeat("0", 64), false); err == nil {
		t.Fatal("wrong pin")
	}
	rec, err := Install(t.Context(), root, f, url, "2025-02-01", snapshot.Hash([]byte(raw)), false)
	if err != nil {
		t.Fatal(err)
	}
	return rec.ID
}
func TestChangesPagingAndIntegrity(t *testing.T) {
	root := t.TempDir()
	old := `{"dataset":[{"identifier":"a","title":"A"},{"identifier":"b"},{"identifier":"d","distribution":[{"accessURL":"https://public.example.org/d"}]},{"identifier":"s"}]}`
	now := `{"dataset":[{"identifier":"a","title":"A2"},{"identifier":"c"},{"identifier":"d","distribution":[{"accessURL":"https://public.example.org/d2"}]},{"identifier":"s"}]}`
	a := importFile(t, root, old, source)
	b := importFile(t, root, now, source)
	if b != importFile(t, root, now, source) {
		t.Fatal("unstable receipt")
	}
	ts := Tools()
	l, err := ts[0].Run(root, []byte(`{"limit":1}`))
	if err != nil || l.(Listing).Total != 2 || *l.(Listing).Next != 1 {
		t.Fatal(l, err)
	}
	q := Request{DirectoryID: b, CompareTo: a, OnlyChanges: true, Page: Page{Limit: 2}}
	raw, _ := json.Marshal(q)
	got, err := ts[1].Run(root, raw)
	if err != nil {
		t.Fatal(err)
	}
	r := got.(Report)
	if r.Total != 4 || *r.Next != 2 || r.Rows[1].Change != "not_observed" || r.Changes["changed"] != 2 || r.Changes["added"] != 1 || *r.AccessChanges != 1 || r.Rows[0].AccessChanged {
		t.Fatal(r)
	}
	q.Offset = *r.Next
	more, err := discover(t.Context(), root, q)
	if err != nil || more.Next != nil || !more.Rows[1].AccessChanged {
		t.Fatal(more, err)
	}
	q.Offset = 0
	q.CompareTo = importFile(t, root, old, source+"0")
	if _, err := discover(t.Context(), root, q); err == nil {
		t.Fatal("mixed endpoint scopes")
	}
	for _, req := range []string{`{}`, `{"directory_id":"../doc"}`, `{"url":"https://example.org"}`, `{"catalog_id":"` + a + `","directory_id":"` + b + `"}`} {
		if _, err := ts[1].Run(root, []byte(req)); err == nil {
			t.Fatal(req)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Entries(ctx, root, b); err == nil {
		t.Fatal("cancel")
	}
	if err := os.WriteFile(filepath.Join(root, folder, b, "source.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ts[1].Run(root, raw); err == nil || !strings.Contains(err.Error(), "digest_mismatch") {
		t.Fatal("tampered directory accepted", err)
	}
}

func TestAdvertisedAccessOrder(t *testing.T) {
	for _, tc := range []struct{ family, before, after string }{
		{"DCAT", `{"dataset":[{"identifier":"x","distribution":[{"accessURL":"https://data.example.org/b"},{"accessURL":"https://data.example.org/a"},{"downloadURL":"https://data.example.org/1"}]}]}`, `{"dataset":[{"identifier":"x","distribution":[{"downloadURL":"https://data.example.org/1"},{"accessURL":"https://data.example.org/a"},{"accessURL":"https://data.example.org/b"}]}]}`},
		{"OGC", `{"collections":[{"id":"x","links":[{"rel":"items","href":"https://data.example.org/b"},{"rel":"items","href":"https://data.example.org/a"}]}]}`, `{"collections":[{"id":"x","links":[{"rel":"items","href":"https://data.example.org/a"},{"rel":"items","href":"https://data.example.org/b"}]}]}`},
	} {
		t.Run(tc.family, func(t *testing.T) {
			root := t.TempDir()
			a := importFile(t, root, tc.before, source)
			for i, raw := range []string{tc.after, strings.Replace(tc.after, ".org/b", ".org/c", 1)} {
				b := importFile(t, root, raw, source)
				got, err := discover(t.Context(), root, Request{DirectoryID: b, CompareTo: a})
				if err != nil || got.Total != 1 || got.Rows[0].Endpoint != "https://data.example.org/a" || *got.AccessChanges != i || got.Rows[0].AccessChanged != (i == 1) {
					t.Fatalf("case %d: %+v %v", i, got, err)
				}
			}
		})
	}
}

func TestOpenAPIAccess(t *testing.T) {
	const before = `{
	  "openapi":"3.1.0", "servers":[{"url":"/v1"}],
	  "security":[],
	  "components":{
	    "securitySchemes":{"client":{"type":"apiKey","name":"X-Client","in":"header"}},
	    "parameters":{"region":{"name":"region","in":"query","required":false}}
	  },
	  "paths":{
	    "/inherit":{"get":{"summary":"Original title"}},
	    "/public":{"get":{"security":[]}},
	    "/local":{"get":{"security":[{"client":[]}],"parameters":[{"in":"query","name":"city","required":false}]}},
	    "/param":{"parameters":[{"$ref":"#/components/parameters/region"}],"get":{"security":[]}},
	    "/override":{"parameters":[{"$ref":"#/components/parameters/region"}],"get":{"security":[],"parameters":[{"in":"query","name":"region","required":false}]}}
	  }
	}`
	root := t.TempDir()
	a := importFile(t, root, before, source)
	for _, tc := range []struct{ old, new, want string }{
		{`"security":[]`, `"security":[{"client":[]}]`, "GET /inherit"},
		{"Original title", "New title", ""},
		{`"city","required":false`, `"city","required":true`, "GET /local"},
		{`"region","in":"query","required":false`, `"region","in":"query","required":true`, "GET /param"},
		{"X-Client", "X-Client-Version", "GET /local"},
	} {
		b := importFile(t, root, strings.Replace(before, tc.old, tc.new, 1), source)
		got, err := discover(t.Context(), root, Request{DirectoryID: b, CompareTo: a, OnlyChanges: true})
		if err != nil || got.Total != 1 || got.Rows[0].Change != "changed" || got.Rows[0].AccessChanged != (tc.want != "") || tc.want != "" && got.Rows[0].ID != tc.want {
			t.Fatalf("change %q: %+v %v", tc.old, got, err)
		}
	}
}
