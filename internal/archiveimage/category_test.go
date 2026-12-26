package archiveimage

import (
	"net/url"
	"strings"
	"testing"
)

func TestCategoryRoutes(t *testing.T) {
	q := Search{Archive: "commons", Category: "Setmana Tràgica", Start: "Semana", Limit: 12, Page: 1}
	address, err := q.address()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(address)
	if err != nil || u.Host != "commons.wikimedia.org" || u.Query().Get("gcmtitle") != "Category:"+q.Category || u.Query().Get("gcmstartsortkeyprefix") != q.Start || u.Query().Get("gcmnamespace") != "6" {
		t.Fatal(address, err)
	}
	for _, change := range []func(*Search){
		func(x *Search) { x.Archive = "icgc" }, func(x *Search) { x.Page = 2 }, func(x *Search) { x.Identifier = "File:A.jpg" },
		func(x *Search) { x.Query = "Mas" }, func(x *Search) { x.RightsDetail = true }, func(x *Search) { x.Category = "https://example.org" },
		func(x *Search) { x.Category = "" }, func(x *Search) { x.Start = "&action=edit" },
	} {
		bad := q
		change(&bad)
		if _, err := bad.address(); err == nil {
			t.Fatal("accepted invalid category route", bad)
		}
	}
}
func TestMDCUntitled(t *testing.T) {
	raw := `{"totalResults":3,"items":[{"collectionAlias":"port","itemId":"1","title":""},{"collectionAlias":"port","itemId":"2","title":"Barcelona"}]}`
	q := Search{Archive: "mdc", Query: "Barcelona", Page: 1, Limit: 2}
	p, err := parsePage(q, []byte(raw), "id", "2026-12-26")
	if err != nil || p.Untitled != 1 || p.Next != 2 || len(p.Rows) != 1 || p.Rows[0].Identifier != "port:2" {
		t.Fatal(p, err)
	}
	if _, err := parsePage(q, []byte(strings.Replace(raw, `"1"`, `"../1"`, 1)), "id", "2026-12-26"); err == nil {
		t.Fatal("untitled row hid malformed identifier")
	}
}
func TestSummaryMustAgreeWithDetailedPDM(t *testing.T) {
	proof := Record{Identifier: "File:Port.jpg", PublisherSHA1: strings.Repeat("a", 40), Eligible: true, License: "PDM-1.0", Author: "Photographer", Attribution: "Source"}
	partial := proof
	partial.Eligible, partial.License, partial.PDMReview = false, "", true
	conflicts := func(p Record) bool {
		return Conflicts([]Page{{Archive: "commons", Rows: []Record{proof, p}}})["commons/"+proof.Identifier]
	}
	if conflicts(partial) {
		t.Fatal("consistent summary")
	}
	for _, change := range []func(*Record){
		func(r *Record) { r.PublisherSHA1 = strings.Repeat("b", 40) }, func(r *Record) { r.Author = "Other" }, func(r *Record) { r.Attribution = "" }, func(r *Record) { r.PDMReview = false },
	} {
		r := partial
		change(&r)
		if !conflicts(r) {
			t.Fatal("missing or contrary evidence", r)
		}
	}
}
