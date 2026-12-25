package sourcedir

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDocumentationFamilies(t *testing.T) {
	for _, tc := range []struct {
		source, doc string
		want        []TextEvidence
	}{
		{source, `{"dataset":[{"identifier":"r","description":{"fr":"moyenne","en":"mean","owner":"ignore"},"dct:abstract":[{"@value":"annual","@language":"en"}],"contactPoint":{"description":"ignore"}}]}`,
			[]TextEvidence{{"description.en", "mean", ""}, {"description.fr", "moyenne", ""}, {"dct:abstract[0].@value", "annual", ""}}},
		{source, `{"collections":[{"id":"r","description":"  Energy \n  in kWh  ","links":[{"description":"ignore"}]}]}`, []TextEvidence{{"description", "Energy in kWh", ""}}},
		{source, `{"openapi":"3.1","paths":{"/station":{"get":{"description":"monthly rainfall"},"post":{"description":"ignore"}}}}`, []TextEvidence{{"description", "monthly rainfall", ""}}},
		{source, `{"resultSetSize":1,"results":[{"resource":{"id":"a","description":"daily totals","columns_field_name":["rain",":@computed_region_bh64_c7uy","t"],"columns_description":["sum in mm","This column was automatically created","mean temperature"]},"creator":{"description":"ignore"}}]}`,
			[]TextEvidence{{"resource.description", "daily totals", ""}, {"resource.columns_description[0]", "sum in mm", "rain"}, {"resource.columns_description[2]", "mean temperature", "t"}}},
		{source, `{"total_count":1,"results":[{"dataset_id":"b","metas":{"default":{"description":"<p>Daily &amp; monthly</p><p><a href='https://invalid.example/'>means</a></p>"}},"fields":[{"name":"t","description_es":"Temperatura media"}]}]}`,
			[]TextEvidence{{"metas.default.description", "Daily & monthly means", ""}, {"fields[0].description_es", "Temperatura media", "t"}}},
		{"https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_search", `{"success":true,"result":{"count":1,"results":[{"id":"a","notes":"Monthly","notes_translated":{"ca":"Mensual","es":"Mensual"},"extras":[{"key":"00. ","value":"ignore"},{"key":"01.Any","value":"Year"}],"resources":[{"description":"ignore"}]}]}}`,
			[]TextEvidence{{"notes", "Monthly", ""}, {"notes_translated.ca", "Mensual", ""}, {"notes_translated.es", "Mensual", ""}, {"extras[1].value", "Year", "Any"}}},
	} {
		t.Run(tc.want[0].Field, func(t *testing.T) {
			root := t.TempDir()
			id := importFile(t, root, tc.doc, tc.source)
			rows, rec, err := Entries(t.Context(), root, id)
			if err != nil || len(rows) != 1 || rows[0].DocumentationLimited || !slices.Equal(rows[0].Documentation, tc.want) {
				t.Fatal(rows, err)
			}
			actual, err := discover(t.Context(), root, Request{DirectoryID: id})
			if err != nil || actual.Current.Source.SHA != rec.SHA || actual.Rows[0].SHA != rows[0].SHA || len(actual.Rows[0].Documentation) != 0 {
				t.Fatal(actual, err)
			}
			if hash(rows) != hash(actual.Rows) {
				t.Fatal("internal evidence changed the public directory response")
			}
			if err := os.WriteFile(filepath.Join(root, folder, id, "source.json"), []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			if got, _, err := Entries(t.Context(), root, id); err == nil || got != nil {
				t.Fatal("returned unverified documentation")
			}
		})
	}
}

func TestDocumentationBoundsAndMarkup(t *testing.T) {
	good := "<script>mean</script><!-- sum --><style>body{display:none}</style><template><template>weighted</template>mode</template><button>click</button><p>Median&nbsp;in <b>kg</b></p>"
	text, ok := documentationText(good)
	if !ok || text != "Median in kg" {
		t.Fatal(text)
	}
	for _, bad := range []string{"abc \u202e", "<script>mean", "<script/>mean</script>", "bad\x00", strings.Repeat("x", maxDocField+1)} {
		if s, ok := documentationText(bad); ok || s != "" {
			t.Fatal("retained invalid text")
		}
	}
	for _, raw := range []object{
		{"columns_field_name": []any{"q\u202e"}, "columns_description": []any{"mean"}},
		{"columns_field_name": []any{"q", "q"}, "columns_description": []any{"sum", "mean"}},
		{"columns_field_name": []any{"q"}, "columns_description": []any{"sum", "mean"}},
		{"columns_field_name": []any{"q"}, "columns_description": []any{strings.Repeat("x", maxDocText)}},
		{"columns_field_name": make([]any, maxDocColumns+1), "columns_description": make([]any, maxDocColumns+1)},
	} {
		raw["description"] = "valid"
		r := Row{API: "socrata"}
		r.readDocumentation(object{"resource": raw})
		if !r.DocumentationLimited || !slices.Equal(r.Documentation, []TextEvidence{{"resource.description", "valid", ""}}) {
			t.Fatal("invalid or ambiguous fields retained")
		}
	}
	r := Row{}
	d := documentation{row: &r}
	for range maxDocParts + 1 {
		d.add("notes", "", "a")
	}
	if len(r.Documentation) != maxDocParts || !r.DocumentationLimited {
		t.Fatal("unbounded evidence count")
	}
}

func TestDocumentationUpstream(t *testing.T) {
	base := "https://" + generalitatHost
	sourceURL := base + "/Medi-Ambient/Waste/69zu-w48s/about_data"
	resource := base + "/resource/8idm-becu.csv?$query=some-filter"
	r := Row{API: "ckan"}
	r.readDocumentation(object{"url": sourceURL, "resources": []any{
		object{"url": resource, "original_url": resource},
		object{"url": base + "/d/aaaa-bbbb"},
		object{"url": base + "/d/69zu-w48s"},
	}})
	want := []DatasetLink{{"url", generalitatHost, "69zu-w48s"}, {"resources[0].original_url", generalitatHost, "8idm-becu"}, {"resources[1].url", generalitatHost, "aaaa-bbbb"}}
	if !slices.Equal(r.Upstream, want) {
		t.Fatal(r.Upstream)
	}
	raw, _ := json.Marshal(r.Upstream)
	if strings.Contains(string(raw), "some-filter") {
		t.Fatal("exposed query")
	}
	for _, bad := range []string{"http://" + generalitatHost + "/d/aaaa-bbbb", base + ".example.org/d/aaaa-bbbb", base + "@example.org/d/aaaa-bbbb", base + "/d/aaaa-bbbb?token=hidden", base + "/d/aaaa-bbbb/external", base + "/d/%61aaa-bbbb", base + "/resource/aaaa-bbbb.exe", base + "/?q=/d/aaaa-bbbb", base + "/d/aaaa-bbbb#frag"} {
		r := Row{API: "ckan"}
		r.readDocumentation(object{"url": bad})
		if len(r.Upstream) != 0 {
			t.Fatal("unsafe or unrelated upstream path retained", bad)
		}
	}
}

func TestDocumentationSaved(t *testing.T) {
	root := os.Getenv("CIVIC_DIRECTORY_STORE")
	if root == "" {
		t.Skip("set CIVIC_DIRECTORY_STORE to a saved publisher directory store")
	}
	ids, err := names(root, folder, "")
	if err != nil || len(ids) == 0 {
		t.Fatal("expected saved directory documents", err)
	}
	var total, withDocs, limited, dataset, columns, upstream int
	for _, id := range ids {
		rows, rec, err := Entries(t.Context(), root, id)
		if err != nil || len(rows) != rec.Entries {
			t.Fatal(id, err)
		}
		total += len(rows)
		for _, r := range rows {
			if len(r.Documentation) > 0 {
				withDocs++
			}
			if r.DocumentationLimited {
				limited++
			}
			bytes := 0
			seen := map[string]bool{}
			for _, p := range r.Documentation {
				if seen[p.Field] || p.Text == "" || p.Field == "" {
					t.Fatal("invalid evidence", id)
				}
				seen[p.Field] = true
				bytes += len(p.Text)
				if p.Column == "" {
					dataset++
				} else {
					columns++
				}
			}
			if bytes > maxDocText || len(r.Documentation) > maxDocParts {
				t.Fatal("budget exceeded", id)
			}
			upstream += len(r.Upstream)
			if r.Portal != "dadesobertes.seu-e.cat" {
				continue
			}
			var expected string
			switch r.ID {
			case "755605a1-6c6a-4089-9be3-666f53de0b0e", "302ac23e-b008-43db-9aa3-9fac0a7fbb1a":
				expected = "69zu-w48s"
			case "38b22b96-2780-4040-93d2-7b7213932b52", "53c7affc-81a2-407c-a26b-e2a7c9b8bdd2":
				expected = "8idm-becu"
			}
			if expected != "" && !slices.ContainsFunc(r.Upstream, func(x DatasetLink) bool { return x.Host == generalitatHost && x.ID == expected }) {
				t.Fatal("missing upstream", r.ID)
			}
		}
	}
	t.Logf("documents=%d entries=%d documented=%d limited=%d dataset_text=%d column_text=%d upstream_links=%d", len(ids), total, withDocs, limited, dataset, columns, upstream)
}
