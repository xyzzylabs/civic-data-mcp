package archives

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewspaperScope(t *testing.T) {
	a, _ := lookup("ia_press")
	q := Request{Archive: a.ID, Action: "records", Query: "Barcelona"}
	raw, err := address(a, q, "")
	if err != nil || !strings.Contains(raw, "q=collection%3Anewspapers+AND+%22Barcelona%22") {
		t.Fatal(raw, err)
	}
	const good = `{"responseHeader":{"status":0,"params":{"qin":"collection:newspapers AND &quot;Barcelona&quot;","fields":"` + pressFields + `","wt":"json","sort":"identifier asc","rows":20,"start":0}},"response":{"numFound":1,"start":0,"docs":[{"identifier":"news-1","title":"Barcelona","collection":["newspapers"],"year":1937,"subject":["City","Port"]}]}}`
	p, err := fixture(t, t.TempDir(), q, raw, good)
	if err != nil || p.Items != 1 || p.Preview[0].Dates[0] != "1937" || p.More {
		t.Fatal(p, err)
	}
	for _, change := range [][2]string{{"Barcelona", "Rome"}, {`["newspapers"]`, `["books"]`}, {`"status":0`, `"status":0,"status":0`}, {`"numFound":1`, `"numFound":2`}, {`"start":0`, `"start":20`}} {
		_, err = fixture(t, t.TempDir(), q, raw, strings.Replace(good, change[0], change[1], 1))
		checkCode(t, err, "invalid_archive")
	}
	for _, query := range []string{"", "x OR *", `" OR "`, "a+b", "https://example.org", strings.Repeat("ü", 161)} {
		q.Query = query
		if _, err = address(a, q, ""); err == nil {
			t.Fatal(query)
		}
	}
	q.Query = strings.Repeat("ü", 160)
	if _, err = address(a, q, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = address(a, q, "501"); err == nil {
		t.Fatal("unbounded page")
	}
}

func TestTrencadisScope(t *testing.T) {
	a, _ := lookup("trencadis")
	q := Request{Archive: a.ID, Action: "records", Set: "1"}
	raw, err := address(a, q, "")
	if err != nil {
		t.Fatal(err)
	}
	const page = `<input id="dem_discovery_search_collection_id" value="1">
 <li><a data-target="#facet">Tipus de document</a><ul class="facet-ul" id="facet" data-total="1"><li><span class="facet_filter_name">Diaris i revistes</span></li></ul></li>
 <div class="content"><h3><a id="item-35" href="/dem/catalog/details/35?collection_id=1&amp;locale=ca">Premsa</a></h3>
 <div data-emerald-hook="discovery_item_details"><p>1901-1937</p></div></div>`
	p, err := fixture(t, t.TempDir(), q, raw, page)
	if err != nil || p.Items != 1 || p.Preview[0].hasYear("1901") {
		t.Fatal(p, err)
	}
	for _, change := range [][2]string{{`data-total="1"`, `data-total="2"`}, {"item-35", "item-36"}, {"collection_id=1", "collection_id=3"}, {"Tipus de document", "Language"}, {"Diaris i revistes", "Books"}} {
		_, err = fixture(t, t.TempDir(), q, raw, strings.Replace(page, change[0], change[1], 1))
		checkCode(t, err, "invalid_archive")
	}
}

func TestPressOffline(t *testing.T) {
	dir := os.Getenv("CIVIC_PRESS_FIXTURES")
	if dir == "" {
		t.Skip("set CIVIC_PRESS_FIXTURES for captured metadata")
	}
	root := t.TempDir()
	var next *Request
	for _, tc := range []struct {
		file string
		q    Request
		want int
	}{
		{"press.html", Request{Archive: "trencadis", Action: "sets"}, 59},
		{"bcntitles.html", Request{Archive: "trencadis", Action: "records", Set: "15245"}, 15},
		{"bcntitles2.html", Request{}, 7},
		{"bcntitle.html", Request{Archive: "trencadis", Action: "record", Identifier: "3157"}, 1},
		{"ianews.json", Request{Archive: "ia_press", Action: "records", Query: "Barcelona"}, 20},
		{"iaitem.json", Request{Archive: "ia_press", Action: "record", Identifier: "contra-infos_238"}, 1},
	} {
		b, err := os.ReadFile(filepath.Join(dir, tc.file))
		if err != nil {
			t.Fatal(err)
		}
		req := tc.q
		if req.Archive == "" {
			if next == nil {
				t.Fatal("missing continuation")
			}
			req = *next
		}
		dry := req
		dry.DryRun = true
		plan, err := fixture(t, root, dry, "", "")
		if err != nil {
			t.Fatal(err)
		}
		got, err := fixture(t, root, req, plan.URL, string(b))
		if err != nil || got.Items != tc.want {
			t.Fatal(tc.file, err, got.Items)
		}
		next = got.Next
	}
	got, err := search(t.Context(), root, Search{Archive: "trencadis"})
	if err != nil || got.Total != 23 || got.Distinct != 22 {
		t.Fatal(got.Total, got.Distinct, err)
	}
}

func TestDirectoryExamples(t *testing.T) {
	dir, _ := list("", DirectoryRequest{})
	for _, r := range dir.Repositories {
		if !r.Example.DryRun {
			t.Fatal(r.ID)
		}
		plan, err := fixture(t, t.TempDir(), r.Example, "", "")
		if err != nil || !plan.DryRun || !strings.HasPrefix(plan.URL, "https://") {
			t.Fatal(r.ID, plan, err)
		}
	}
}
