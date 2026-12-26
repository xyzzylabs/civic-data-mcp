package sourcefinder

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcepack"
)

func testGap() (sourcepack.Result, archiveimage.Page) {
	pin := strings.Repeat("a", 64)
	item := sourcepack.Item{Pin: sourcepack.Pin{Key: "private-key", Kind: "archive_image", ID: pin}, Status: "rights_review_required"}
	p := archiveimage.Page{ID: pin, Archive: "commons", Rows: []archiveimage.Record{{
		Identifier: "File:Festa local a Vic.jpg", Title: "Festa local a Vic.jpg", Categories: []string{"PD-old-70-expired", "Festa local"},
		PublisherSHA1: strings.Repeat("b", 40), Review: "Not approved",
	}}}
	return sourcepack.Result{Items: []sourcepack.Item{item}}, p
}

func TestAutomaticBrief(t *testing.T) {
	pack, p := testGap()
	q := PublicBrief{Publishers: []string{"icgc", "mdc", "commons"}}
	jobs, _, _, err := prepareBrief(t.Context(), pack, []archiveimage.Page{p}, q)
	if err != nil || len(jobs) != 1 || len(jobs[0].routes) != 3 {
		t.Fatal(err, jobs)
	}
	j := jobs[0]
	if j.Queries[0] != "festa local vic" || j.routes[2].Category != "Festa local" || j.routes[2].Start != "Festa" {
		t.Fatal(j)
	}
	for _, r := range j.routes {
		page, err := preview(t.Context(), r)
		if err != nil || strings.Contains(page.MetadataURL, j.Key) || strings.Contains(page.MetadataURL, p.ID) {
			t.Fatal(page, err)
		}
	}
	for _, targets := range [][]Target{
		{{Key: "not-found"}}, {{Key: j.Key, Start: "Festa"}}, {{Key: j.Key, Queries: []string{"https://example.com"}}}, {{Key: j.Key}, {Key: j.Key}},
	} {
		q.Targets = targets
		if _, _, _, err := prepareBrief(t.Context(), pack, []archiveimage.Page{p}, q); err == nil {
			t.Fatal(targets)
		}
	}
	q.Targets = nil
	pack.Items[0].Status = "included"
	jobs, _, _, err = prepareBrief(t.Context(), pack, []archiveimage.Page{p}, q)
	if err != nil || len(jobs) != 0 {
		t.Fatal(jobs, err)
	}
}

func TestDifferentWorkAndScene(t *testing.T) {
	pack, p := testGap()
	_, blocked, _, err := prepareBrief(t.Context(), pack, []archiveimage.Page{p}, PublicBrief{})
	if err != nil {
		t.Fatal(err)
	}
	blocked.assets["existing"] = true
	rec := func(name string) archiveimage.Record {
		return archiveimage.Record{Identifier: "File:" + name + ".jpg", Title: "Festa local", Description: "Vic 1912", Eligible: true, License: "CC0-1.0"}
	}
	alias := rec("Festa_local_a_Vic")
	same := rec("duplicate")
	same.PublisherSHA1 = p.Rows[0].PublisherSHA1
	wrong := rec("modern")
	wrong.Uploaded, wrong.DateStatement, wrong.Description = "1912", "1912", "Vic today"
	derivative := rec("copy")
	derivative.Description += " crop of File:Festa local a Vic.jpg"
	extra := archiveimage.Page{Archive: "commons", ID: "s", Rows: []archiveimage.Record{rec("chosen"), alias, same, wrong, derivative, rec("used")}}
	used := archiveimage.Page{ID: "pin", Archive: "commons", Rows: []archiveimage.Record{rec("used")}, Image: &archiveimage.Image{SHA: "existing"}}
	target := Target{Queries: []string{"Festa local"}, Require: "Vic 1912"}
	results, count := rankAlternatives(target, newSession([]archiveimage.Page{p, extra, used}, nil), blocked)
	for _, r := range results {
		if r.Identifier != "File:chosen.jpg" {
			t.Fatal("duplicate, derivative or wrong year", r)
		}
	}
	if len(results) != 1 || results[0].Preview == nil || count != 5 {
		t.Fatal(results, count)
	}
}

func TestAlternativeContract(t *testing.T) {
	id := strings.Repeat("1", 64)
	for _, suffix := range []string{`"targets":[]`, `"targets":[{"key":"a","queries":["a","b","c"]}]`, `"publishers":["any"]`, `"limit":13`, `"url":"https://example.com"`} {
		if _, err := OnlineAlternatives().Run(t.TempDir(), []byte(`{"package_id":"`+id+`",`+suffix+`}`)); err == nil || !strings.Contains(err.Error(), "invalid_request") {
			t.Fatal(suffix, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := alternatives(ctx, t.TempDir(), PublicBrief{Brief: Brief{PackageID: id}}, nil); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestAlternativeStore(t *testing.T) {
	root := os.Getenv("CIVIC_ALTERNATIVES_STORE")
	path := os.Getenv("CIVIC_ALTERNATIVES_REQUEST")
	if root == "" || path == "" {
		t.Skip("set CIVIC_ALTERNATIVES_STORE and CIVIC_ALTERNATIVES_REQUEST to the Barcelona fixture")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var brief Brief
	if err = json.Unmarshal(b, &brief); err != nil {
		t.Fatal(err)
	}
	result, err := LocalAlternatives().Run(root, b)
	if err != nil {
		t.Fatal(err)
	}
	got := result.(Alternatives)
	if got.Requests != 0 || len(got.Rows) != 2 || got.Rows[0].Matches != 0 || len(got.Rows[0].References) != 2 || got.Rows[1].Status != "review_replacement" {
		t.Fatal(got)
	}
	r := got.Rows[1].Options[0]
	if r.License != "PDM-1.0" || r.Author != "Adolf Mas i Ginestà" || r.Width != 540 || r.Height != 227 || r.Image == "" || r.Image == got.Rows[1].Original {
		t.Fatal(r)
	}
}
