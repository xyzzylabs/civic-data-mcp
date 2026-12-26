package timeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/history"
	"github.com/xyzzylabs/civic-data-mcp/internal/press"
)

func find(t *testing.T, root string, q Request) Results {
	t.Helper()
	got, err := search(t.Context(), root, q)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func addPage(t *testing.T, root, date, content string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "edition.txt")
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	q := press.ImportRequest{Source: press.Source{Newspaper: "Butlletí sintètic", IssueDate: date, SourceURL: "https://example.org/issue", AccessDate: "2020-03-01", SHA256: snapshot.Hash([]byte(content))}, Engine: "text", PageNumber: 1}
	raw, _ := json.Marshal(q)
	if _, err := press.Import(t.Context(), root, p, bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
}

func TestIndependentYearsAndEditions(t *testing.T) {
	root := t.TempDir()
	addPage(t, root, "1891-01-31", "Girona.")
	addPage(t, root, "1891-01-31", "Girona. Girona.")
	addPage(t, root, "1896-07-11", "Gerona.")
	addPage(t, root, "1896-07-12", "Girona.")
	if _, err := press.BuildIndex(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	q := Request{Query: "17079", Kind: "municipality", Order: "chronological", Index: "required", CrossYear: true, Limit: 1}
	a := find(t, root, q)
	if a.Total != 3 || a.LinkCount != 1 || a.CrossYear != 1 || len(a.Links) != 1 || a.Next == nil || *a.Next != 1 || len(a.Rows) != 1 {
		t.Fatalf("%+v", a)
	}
	g := a.Links[0]
	if g.Code != "17079" || g.Records != 3 || g.YearCount != 2 || g.First != "1891" || g.Last != "1896" || len(g.Examples) != 3 || a.Rows[0].Observations != 2 || a.Rows[0].Match != "code" || len(a.NameEvidence) != 1 || a.NameEvidence[0].URL == "" {
		t.Fatal(g, a.Rows)
	}
	q.Offset, q.Limit, q.Index = 1, 20, "scan"
	b := find(t, root, q)
	if len(b.Rows) != 2 || b.Rows[0].ID == a.Rows[0].ID || !reflect.DeepEqual(a.Links, b.Links) || b.Next != nil {
		t.Fatal(b)
	}
	q.Offset, q.Index = 0, "required"
	c := find(t, root, q)
	if !reflect.DeepEqual(c.Rows, append(a.Rows, b.Rows...)) {
		t.Fatal(c)
	}
	q.Until = "1891"
	if got := find(t, root, q); got.Total != 0 || got.LinkCount != 0 {
		t.Fatal(got)
	}
	q.CrossYear = false
	q.From = "1891-01-31"
	q.Query = "Gerona"
	if got := find(t, root, q); got.Total != 1 || got.Rows[0].Evidence.Expression != "Girona" || got.Rows[0].Match != "variant" {
		t.Fatal(got)
	}
}

func TestDateRoleAndConflicts(t *testing.T) {
	date := func(y, role string) history.Date {
		return history.Date{Start: y + "-01-01", End: y + "-12-31", Role: role}
	}
	work, mention := date("2011", "published_date"), date("2010", "mention")
	if y, role := year([]history.Date{work, mention}); y != "2011" || role != "published_date" {
		t.Fatal(y, role)
	}
	for _, ds := range [][]history.Date{nil, {work, date("2012", "published_date")}, {{Start: "1910-01-01", End: "1911-01-01"}}} {
		if y, _ := year(ds); y != "" {
			t.Fatal(ds)
		}
	}
}

func TestReviewedPairsNeverBridge(t *testing.T) {
	rows := map[string]*Row{}
	for i, name := range []string{"Ajuntament de Barcelona", "Barcelona City Council", "Ayuntamiento de Barcelona", "Ajuntament de Barcelona", "Ajuntament de Barcelona", "Ajuntament de Barcelona"} {
		id := string(rune('a' + i))
		role, match := "mention", "phrase"
		if i == 4 {
			role = "possible_repository_mark"
		}
		if i == 5 {
			match = "ocr"
		}
		rows[id] = &Row{ID: id, Source: newspaper, Match: match, Mentions: []history.Entity{{Kind: "organization", Text: name, Name: name, Role: role}}}
	}
	groups, err := buildGroups(t.Context(), rows)
	if err != nil || len(groups) != 2 {
		t.Fatal(err, groups)
	}
	for _, g := range groups {
		if g.Records != 3 || g.Variant == nil || g.Variant.URL == "" || g.CrossYear {
			t.Fatal(g.Link)
		}
	}
}

func TestRankAndWindow(t *testing.T) {
	x, err := history.NewResolver(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := newRanker(Request{Query: "Girona", Limit: 10}, x)
	for _, h := range []Row{
		{ID: "province", Title: "Província de Girona", Source: archive},
		{ID: "ocr", Title: "ocr", Source: newspaper, Match: "ocr"},
		{ID: "city", Title: "Girona", Source: data, Mentions: x.Text("Girona.")},
	} {
		if err := r.add(h, []string{h.Title}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := r.finish(t.Context())
	if err != nil || out.Total != 3 || out.Rows[0].ID != "city" || out.Rows[2].Match != "ocr" || !slices.Contains(out.Rows[1].Reasons, "literal_only") || out.LinkCount != 0 {
		t.Fatal(out, err)
	}
	r.Mode = "phrase"
	r.normalized = "universitat de barcelona"
	if r.lexical("item", []string{"Universitat de", "Barcelona"}) != "" {
		t.Fatal("phrase joined across fields")
	}
}

func TestTimelineValidation(t *testing.T) {
	root := t.TempDir()
	for _, q := range []Request{{Query: "..."}, {Query: "BC", Limit: 21}, {Query: "BC", Offset: -1}, {Query: "BC", From: "1900-02-29"}, {Query: "BC", From: "1902", Until: "1901"}, {Query: "BC", Sources: []string{archive, archive}}, {Query: "BC", OCR: true, Sources: []string{data}}, {Query: "BC", Sources: []string{archive}, Modern: []string{"x"}}, {Query: "BC", Modern: []string{"x"}}, {Query: "BC", Kind: "person"}} {
		if _, err := search(t.Context(), root, q); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := search(ctx, root, Request{Query: "BC"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := find(t, root, Request{Query: "Girona"}); got.Total != 0 || got.Rows == nil || got.Links == nil {
		t.Fatal(got)
	}
}

func TestTimelineReal(t *testing.T) {
	root := os.Getenv("CIVIC_TIMELINE_STORE")
	if root == "" {
		t.Skip("requires saved multi-source fixtures")
	}
	for _, c := range []struct {
		name, kind, first, last string
		count                   int
	}{
		{"Gerona", "municipality", "1891", "2017", 7}, {"034308", "street", "1878", "1896", 3},
		{"Universitat de Barcelona", "organization", "2011", "2019", 9},
		{"Biblioteca de l'Institut d'Estudis Catalans", "organization", "1852", "1938", 4},
	} {
		got := find(t, root, Request{Query: c.name, Kind: c.kind, Index: "required"})
		if got.Total != c.count || got.CrossYear != 1 || len(got.Links) != 1 || got.Links[0].First != c.first || got.Links[0].Last != c.last {
			t.Fatal(c.name, got.Total, got.Links)
		}
	}
}

func TestFilterCannotManufactureLinkYear(t *testing.T) {
	x, err := history.NewResolver(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := newRanker(Request{Query: "Girona", Limit: 10, Until: "2000-12-31"}, x)
	for _, role := range []string{"published_date", "mention"} {
		h := Row{ID: role, Source: archive, Title: "Girona", Mentions: x.Text("Girona."), Dates: []history.Date{
			{Start: "1991-01-01", End: "1991-12-31", Role: role},
			{Start: "2012-01-01", End: "2012-12-31", Role: "published_date"},
		}}
		if err := r.add(h, []string{h.Title}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := r.finish(t.Context())
	if err != nil || out.Total != 2 || len(out.Links) != 1 || out.Links[0].YearCount != 0 || len(out.Rows[0].Dates) != 1 {
		t.Fatal(out, err)
	}
}

func TestFullNameExcerpt(t *testing.T) {
	root := t.TempDir()
	addPage(t, root, "1878-11-01", "LA CAMPANA. Rambla del mitj.")
	got := find(t, root, Request{Query: "La Rambla", Sources: []string{newspaper}})
	if got.Total != 1 || got.Rows[0].Match != "variant" || got.Rows[0].Evidence.Excerpt == nil || got.Rows[0].Evidence.Excerpt.Match != "Rambla del mitj" {
		t.Fatal(got)
	}
}

func TestMixedOCRDoesNotLink(t *testing.T) {
	root := t.TempDir()
	addPage(t, root, "1891-01-31", "Barcelona i Gironx.")
	addPage(t, root, "1896-07-11", "Barcelona i Girona.")
	q := Request{Query: "Barcelona Girona", Sources: []string{newspaper}, OCR: true}
	got := find(t, root, q)
	if got.Total != 2 || got.LinkCount != 0 || got.Rows[0].Match != "all_words" || got.Rows[1].Match != "ocr" || !got.Rows[1].Evidence.Excerpt.Approximate {
		t.Fatal(got)
	}
}

func TestReferenceIsNotEvidence(t *testing.T) {
	root := t.TempDir()
	q := Request{Query: "Barcelona 1938", IncludeContext: true, ContextPublisher: "icrc"}
	got := find(t, root, q)
	if got.Total != 0 || got.EventContext == nil || got.EventContext.Total != 1 || got.EventContext.Rows[0].Status != "reference_only" {
		t.Fatal(got)
	}
	got.EventContext = nil
	if plain := find(t, root, Request{Query: q.Query}); !reflect.DeepEqual(got, plain) {
		t.Fatal("reference changed timeline evidence")
	}
	q.From, q.Until = "1938-03-17", "1938-03-17"
	if got := find(t, root, q); got.EventContext.Total != 0 {
		t.Fatal("year-only link returned as exact day")
	}
}
