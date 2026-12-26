package sourcefinder

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestPreviewAndValidation(t *testing.T) {
	root := t.TempDir()
	online := Online()
	for _, q := range []string{
		`{"needs":[]}`,
		`{"needs":[{"key":"../file","query":"harbor"}]}`,
		`{"needs":[{"key":"city","query":"Barcelona"},{"key":"city","query":"Girona"}]}`,
		`{"needs":[{"key":"air","query":"1938","archive":"commons"}]}`,
		`{"needs":[{"key":"town","query":"Barcelona"}],"limit":9}`,
		`{"needs":[{"key":"town","query":"Barcelona"}],"publishers":["commons","commons"]}`,
		`{"needs":[{"key":"town","query":"Barcelona"}],"publishers":["unknown"]}`,
		`{"needs":[{"key":"town","query":"Barcelona"}],"publishers":["commons"],"collection":"vistes"}`,
		`{"needs":[{"key":"town","query":"Barcelona","url":"https://localhost"}]}`,
		`{"needs":[{"key":"town","query":"Barcelona"},{"key":"bad","query":"https://localhost"}],"dry_run":true}`,
	} {
		if _, err := online.Run(root, []byte(q)); err == nil {
			t.Fatal(q)
		}
	}
	valid := []byte(`{"needs":[{"key":"private-1","query":"Exposició","place":"Barcelona","archive":"icgc","identifier":"vistes:123"}],"dry_run":true}`)
	raw, err := online.Run(root, valid)
	if err != nil {
		t.Fatal(err)
	}
	report := raw.(Report)
	if len(report.Rows[0].Attempts) != 3 || report.Rows[0].Status != "planned" || report.Requests != 0 || !report.DryRun {
		t.Fatal(report)
	}
	for _, a := range report.Rows[0].Attempts {
		if a.Status != "planned" || strings.Contains(a.URL, "private") || strings.Contains(a.URL, "123") {
			t.Fatal(a)
		}
	}
	if _, err = Offline().Run(root, valid); err == nil {
		t.Fatal("offline accepted acquisition arguments")
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal("unexpected preview write")
	}
}

func TestDuplicateRequestsAndBusyPublisher(t *testing.T) {
	q := OnlineRequest{Request: Request{Needs: []Need{{Key: "a", Query: "Harbor"}, {Key: "b", Query: "Harbor"}, {Key: "c", Query: "Mountains"}}}}
	q.Publishers = []string{"icgc", "commons"}
	calls := 0
	fetch := func(ctx context.Context, _ string, r archiveimage.Search) (archiveimage.Page, error) {
		calls++
		if r.Archive == "commons" {
			return archiveimage.Page{}, archiveimage.ErrCommonsBusy
		}
		p, err := preview(ctx, r)
		p.ID = snapshot.Hash([]byte(p.MetadataURL))
		p.Metadata = p.ID
		if r.Query == "Mountains" {
			return p, err
		}
		total := 2
		if r.Identifier == "" {
			p.PublisherTotal = &total
			p.Rows = []archiveimage.Record{{Title: "Valley", Identifier: "vistes:1"}, {Title: "Harbor", Identifier: "vistes:2"}}
		} else {
			if r.Identifier != "vistes:2" {
				t.Fatal(r)
			}
			p.Rows = []archiveimage.Record{{Title: "Harbor", Identifier: r.Identifier, Eligible: true, License: "CC0-1.0", Width: 4000}}
		}
		return p, err
	}
	x, err := run(t.Context(), t.TempDir(), q, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 4 || x.Requests != 4 || !x.Incomplete || x.Ready != 0 || len(x.Package.Missing) != 3 {
		t.Fatal(x)
	}
	if x.Rows[0].Status != "preview_available" || x.Rows[1].Attempts[0].Status != "reused" || x.Rows[2].Attempts[1].Status != "skipped" || x.Rows[2].Status != "search_incomplete" {
		t.Fatal(x.Rows)
	}
	c := x.Rows[0].Candidates[0]
	if c.Origin != "online" || c.Preview == nil || !c.Preview.DryRun || c.Preview.Metadata != x.Rows[0].Attempts[1].ID || c.Preview.Width != 1024 || x.Rows[0].Attempts[2].Error != "publisher_busy" {
		t.Fatal(c)
	}
}

func TestLocalMatchingAndConflicts(t *testing.T) {
	n := Need{Archive: "commons", Identifier: "File:Port_1938.jpg", Query: "Port"}
	r := archiveimage.Record{Identifier: "File:Port 1938.jpg", Title: "Port 1938", Uploaded: "2013", DateStatement: "2018", Eligible: true, License: "CC0-1.0"}
	p := archiveimage.Page{ID: "pin1", Archive: "commons", Image: &archiveimage.Image{SHA: "one"}, Rows: []archiveimage.Record{r}}
	pages := []archiveimage.Page{p}
	result := func(n Need) []Candidate {
		s := newSession(pages, nil)
		return match(n, pages, nil, s.locations(), nil)
	}
	if rows := result(n); len(rows) != 1 || state(n, rows, 1, nil) != "ready" {
		t.Fatal(rows)
	}
	for _, query := range []string{"2013", "2018", "Port 193", "ort"} {
		if rows := result(Need{Query: query}); len(rows) != 0 {
			t.Fatal(rows)
		}
	}
	if lexical(Need{Query: "exposicio", Place: "Barcelona"}, "Exposició Universal", "Barcelona") != "title_phrase" {
		t.Fatal("accent and place")
	}
	p.ID, p.Image = "pin2", &archiveimage.Image{SHA: "two"}
	pages = append(pages, p)
	if rows := result(n); len(rows) != 2 || state(n, rows, 1, nil) != "choose_image" {
		t.Fatal(rows)
	}
	p.ID, p.Image = "denied", nil
	p.Rows = []archiveimage.Record{{Identifier: "File:Port_1938.jpg", Review: "restricted"}}
	pages = append(pages, p)
	if rows := result(n); len(rows) != 1 || rows[0].Image != "" || rows[0].Preview != nil || rows[0].Status != "rights_conflict" {
		t.Fatal(rows)
	}
	c := match(Need{Query: "Harbor"}, pages[:1], nil, locations{}, map[string]bool{})
	if len(c) != 0 {
		t.Fatal(c)
	}
}
func TestPublisherRelatedIsNotASubstitute(t *testing.T) {
	n := Need{Query: "Air raid 1938"}
	p := archiveimage.Page{ID: "m", Archive: "commons", Rows: []archiveimage.Record{{Identifier: "File:Today.jpg", Title: "A church today", Eligible: true}}}
	hits := map[string]bool{"commons/File:Today.jpg": true}
	c := match(n, []archiveimage.Page{p}, nil, locations{}, hits)
	if len(c) != 1 || c[0].Match != "publisher" || c[0].Preview != nil || state(n, c, 1, nil) != "review" {
		t.Fatal(c)
	}
}
func TestFatalAndCanceled(t *testing.T) {
	q := OnlineRequest{Request: Request{Needs: []Need{{Key: "x", Query: "Old city"}}}}
	calls := 0
	sentinel := &snapshot.Error{Code: "digest_mismatch"}
	fail := func(context.Context, string, archiveimage.Search) (archiveimage.Page, error) {
		calls++
		return archiveimage.Page{}, sentinel
	}
	if _, err := run(t.Context(), t.TempDir(), q, fail); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := run(ctx, t.TempDir(), q, fail); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
}
func TestSavedSubjects(t *testing.T) {
	root := os.Getenv("CIVIC_SOURCEFINDER_STORE")
	if root == "" {
		t.Skip("set CIVIC_SOURCEFINDER_STORE to the mixed Barcelona fixture")
	}
	q := Request{Needs: []Need{
		{Key: "air", Query: "March 1938"},
		{Key: "expo", Query: "Exposicio universal 1888", Archive: "icgc", Identifier: "vistes:2083"},
		{Key: "games", Query: "Olympic Games 1992"},
		{Key: "week", Query: "Setmana Tragica"},
	}}
	raw, _ := json.Marshal(q)
	r, err := Offline().Run(root, raw)
	if err != nil {
		t.Fatal(err)
	}
	x := r.(Report)
	if x.Ready != 0 || x.Requests != 0 || len(x.Rows) != 4 {
		t.Fatal(x)
	}
	for i, status := range []string{"review", "choose_image", "choose_image", "review"} {
		if x.Rows[i].Status != status {
			t.Fatal(x.Rows[i])
		}
	}
	if x.Rows[0].Candidates[0].Status != "rights_review_required" || x.Rows[1].Candidates[1].Match != "identity" || x.Rows[2].Candidates[0].License != "CC-BY-3.0" || x.Rows[3].Candidates[0].Archive != "amb" {
		t.Fatal(x)
	}
}

func TestArchiveVisibility(t *testing.T) {
	total := 8
	pages := []archiveimage.Page{
		{Archive: "icgc", PublisherTotal: &total, Rows: []archiveimage.Record{{Identifier: "v:1", Title: "Port 1900"}, {Identifier: "v:2", Title: "Port 1933"}}},
		{Archive: "mdc", PublisherTotal: &total, Rows: []archiveimage.Record{{Identifier: "m:3", Title: "Port 1930"}}},
	}
	c := match(Need{Query: "Port"}, pages, nil, locations{}, nil)
	if len(c) != 3 || c[0].Archive != "icgc" || c[1].Archive != "mdc" || c[1].Inspect == nil || c[1].Preview != nil {
		t.Fatal(c)
	}
}
