package history

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func testFinder(t *testing.T) finder {
	t.Helper()
	roads, err := newStreetIndex(nil)
	if err != nil {
		t.Fatal(err)
	}
	return finder{targets: &targets{cells: map[[2]string][]Link{}}, roads: roads, places: newEntityIndex(nil)}
}

func TestFormerStreetNames(t *testing.T) {
	f := testFinder(t)
	var reviewed []rename
	if err := json.Unmarshal(streetNames, &reviewed); err != nil {
		t.Fatal(err)
	}
	if len(reviewed) < 30 {
		t.Fatal("missing reviewed names")
	}
	seen := map[string]bool{}
	for _, v := range reviewed {
		if len(v.Code) != 6 || !strings.HasPrefix(v.URL, "https://") || v.AccessDate == "" || seen[v.Former] {
			t.Fatal(v)
		}
		seen[v.Former] = true
		for _, names := range [][2]string{{v.Current, v.Former}, {v.Former, v.Current}} {
			h, text, err := f.describe(archives.Item{Titles: []string{names[0]}})
			f.Request = Request{Street: names[1]}
			if err != nil || len(h.Entities) == 0 || !f.matches(h, text) || !slices.ContainsFunc(h.Entities, func(e Entity) bool {
				return e.Kind == "street" && e.Code == v.Code && e.Name == v.Current && e.Text == names[0]
			}) {
				t.Fatalf("unresolved street %v: %v %v", names, h.Entities, err)
			}
		}
	}
	for _, s := range []string{"Gran Via a Barcelona", "Gran Via", "Gran Via Aragó", "Via Laietanament", "Via, Laietana", "Barcelona Diagonal", "Generalísimo Franco"} {
		if got := f.roads.extract("titles", s); len(got) != 0 {
			t.Errorf("%s matched %+v", s, got)
		}
	}
	for text, want := range map[string]string{"GRAN VÍA A": "177101", "Carrer de Santa Magdalena Sofia": "317109", "carrer de santa magdalena": "317007", "carrer de l’aviador franco": "028906"} {
		if got := f.roads.extract("titles", text); len(got) != 1 || got[0].Code != want {
			t.Errorf("%q matched %+v", text, got)
		}
	}
}

func TestHistoryIntersectionAndEvidence(t *testing.T) {
	f := testFinder(t)
	row := archives.Item{ID: "2004", Updated: "2025-12-01", Titles: []string{"Gran Via A, 1912. Visita de 1930 a Gerona"}, Publishers: []string{"Universitat Politècnica de Barcelona"}, Dates: []string{"2012", "2022-01-02T00:00:00Z", "2022-01-02"}}
	hit, text, err := f.describe(row)
	if err != nil || len(hit.Dates) != 3 {
		t.Fatal(hit, err)
	}
	for _, q := range []Request{
		{Query: "Laietana 1912", Street: "Via Laietana", From: "1912-04-20", Until: "1912-04-20", Municipality: "Girona", Organization: "Universitat Politècnica de Catalunya", DateRole: "mention"},
		{Query: "Gerona", Municipality: "17079", Street: "177101", From: "2012", DateRole: "published_date"},
		{Street: "Gran Vía Layetana", Kind: "organization"},
	} {
		if err := q.validate(); err != nil {
			t.Fatal(err)
		}
		f.Request = q
		if !f.matches(hit, text) {
			t.Fatal(q, hit)
		}
	}
	for _, q := range []Request{{From: "1913", Until: "1929"}, {Until: "2000", DateRole: "published_date"}, {From: "2022"}, {Query: "2004"}, {Query: "2025"}, {Kind: "street", Municipality: "Barcelona"}, {Organization: "Universitat de Barcelona"}} {
		if err := q.validate(); err != nil {
			t.Fatal(err)
		}
		f.Request = q
		if f.matches(hit, text) {
			t.Fatal("false match", q)
		}
	}
	if _, _, err = f.describe(archives.Item{Titles: []string{strings.Repeat("x", 129<<10)}}); err == nil {
		t.Fatal("accepted oversized item")
	}
}

func TestModernMatchesOnlyProjectMatchedCells(t *testing.T) {
	f := testFinder(t)
	page := portals.Result{Request: portals.Request{DatasetID: "test"}, CaptureID: strings.Repeat("a", 64), Sources: []portals.Source{{}}, Rows: []map[string]any{
		{"NOM_ENS": "Ajuntament de Barcelona", "municipi": "Barcelona", "other": "private", "codi_municipi_ine": "08019", "Codi_via": "177101", "nom via": "Via Laietana"},
		{"NOM_ENS": "Ajuntament de Barcelona i altres", "municipi": "Barcelona Nord", "codi_municipi_ine": 8019, "nom via": "Laietana"},
	}}
	if err := f.indexPage(page); err != nil {
		t.Fatal(err)
	}
	hit, _, err := f.describe(archives.Item{Titles: []string{"Gran Via A"}, Coverage: []string{"Barcelona"}, Publishers: []string{"Ayuntamiento de Barcelona"}})
	if err != nil {
		t.Fatal(err)
	}
	links, extra := f.links(hit.Entities, hit.Variants)
	if len(links) != 4 || extra != 0 || !slices.ContainsFunc(links, func(l Link) bool { return l.Kind == "organization" && l.Basis == "reviewed_variant" }) {
		t.Fatal(links)
	}
	for _, l := range links {
		if l.Row != 1 || l.Value == "private" || l.Capture != page.CaptureID || l.Column == "Codi_via" {
			t.Fatal(l)
		}
	}
}

func TestHoldingInstitutionIsScoped(t *testing.T) {
	f := testFinder(t)
	page := portals.Result{Portal: "generalitat", Request: portals.Request{DatasetID: "t3s8-kna9"}, CaptureID: strings.Repeat("b", 64), Sources: []portals.Source{{}}, Rows: []map[string]any{
		{"exemplar_f_sic": "Biblioteca de Catalunya; Parlament de Catalunya"},
		{"exemplar_f_sic": "Biblioteca de Catalunya"},
	}}
	if err := f.indexPage(page); err != nil {
		t.Fatal(err)
	}
	page.Request.DatasetID = "other"
	if err := f.indexPage(page); err != nil {
		t.Fatal(err)
	}
	h, _, err := f.describe(archives.Item{Titles: []string{"Biblioteca de Catalunya"}})
	if err != nil {
		t.Fatal(err)
	}
	links, _ := f.links(h.Entities, h.Variants)
	if len(links) != 1 || links[0].Row != 2 || links[0].Basis != "holding_institution_name" {
		t.Fatal(links)
	}
}

func TestHistoryValidation(t *testing.T) {
	root := t.TempDir()
	id := strings.Repeat("a", 64)
	for _, q := range []Request{{From: "1900-02-29"}, {From: "1920", Until: "1900"}, {From: "0000"}, {Until: "2019-13"}, {Offset: -1}, {Limit: 21}, {Archive: "other"}, {Street: "!!"}, {DateRole: "updated"}, {Kind: "person"}, {Modern: []string{"../"}}, {Modern: []string{id, id}}, {Modern: make([]string, 5)}} {
		if _, err := search(context.Background(), root, q); err == nil {
			t.Fatal(q)
		}
	}
	r, err := search(context.Background(), root, Request{})
	if err != nil || r.Total != 0 || r.Rows == nil || r.References[0].Installed {
		t.Fatal(r, err)
	}
	dir := filepath.Join(root, referenceDir)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("search wrote to the store")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, references[0].SHA)
	if err := os.WriteFile(fake, []byte("unverified"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportReference(root, fake); err == nil {
		t.Fatal("accepted unknown reference")
	}
	if _, err := search(context.Background(), root, Request{}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
}

func TestHistoryStreetExport(t *testing.T) {
	file := os.Getenv("CIVIC_HISTORY_STREETS")
	if file == "" {
		t.Skip("set CIVIC_HISTORY_STREETS to the reviewed CSV")
	}
	root := t.TempDir()
	for range 2 {
		if ref, err := ImportReference(root, file); err != nil || ref.Rows != 4770 || !ref.Installed {
			t.Fatal(ref, err)
		}
	}
	regs, err := loadReferences(root)
	if err != nil || len(regs.streets) != 4770 {
		t.Fatal(err)
	}
	x, err := newStreetIndex(regs.streets)
	if err != nil {
		t.Fatal(err)
	}
	if got := x.extract("coverage", "Carrer de Santa Magdalena Sofia"); len(got) != 1 || got[0].Code != "317109" {
		t.Fatal(got)
	}
	for _, r := range regs.streets {
		if got := x.extract("titles", r.name); len(got) != 1 || got[0].Code != r.code || got[0].Text != r.name {
			t.Errorf("failed round-trip %q: %v", r.name, got)
		}
		if x.names[catalog.Normalize(r.name)].Code != r.code {
			t.Fatal("non-unique street", r)
		}
	}
}

func TestSavedHistory(t *testing.T) {
	root := os.Getenv("CIVIC_HISTORY_STORE")
	if root == "" {
		t.Skip("set CIVIC_HISTORY_STORE to the reviewed QA collection")
	}
	run := func(q Request) Results {
		r, err := search(context.Background(), root, q)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a := run(Request{Street: "Gran Via A", Linked: true, Limit: 1})
	b := run(Request{Street: "Via Laietana", Offset: 1})
	if a.Total != 2 || b.Total != 2 || a.Next == nil || *a.Next != 1 || b.Next != nil || a.Rows[0].Record == b.Rows[0].Record || a.Rows[0].Links[0].Code != "177101" {
		t.Fatal("unexpected linked street results")
	}
	if run(Request{Street: "Via Laietana", From: "1912", Until: "1912", DateRole: "mention"}).Total != 1 {
		t.Fatal("unexpected street date")
	}
	issue := run(Request{Query: "La Abeja", From: "1862-01-01", Until: "1862-01-01"})
	if issue.Total != 1 || issue.Matching != 2 || len(issue.Rows[0].Views) != 2 {
		t.Fatal(issue)
	}
	if run(Request{Query: "Orange Honey", From: "2022"}).Total != 0 {
		t.Fatal("accession day matched")
	}
}
