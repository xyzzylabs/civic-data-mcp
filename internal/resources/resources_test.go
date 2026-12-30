package resources

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const day = "2026-01-02"

func makeResource(id string) Resource {
	return Resource{ID: id, Name: "annual.csv", URL: "https://data.example.org/" + id, Kind: "csv", Annual: &Annual{Series: "counts", Year: "year", Group: "area", Metric: "measure", Value: "count", Measures: []Measure{{"open", "sites"}, {"closed", "sites"}}}}
}
func manifest(rs ...Resource) Index {
	return Index{Schema: "resource-index/v1", Catalogs: []Catalog{{ID: "direct", Role: "publisher", AccessDate: day, Datasets: []Dataset{{ID: "facilities", Title: "Sites", Identifier: "record", Resources: rs}}}}}
}
func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T, idx Index, blobs ...string) (string, string) {
	t.Helper()
	root := t.TempDir()
	for _, s := range blobs {
		put(t, filepath.Join(root, snapshot.Hash([]byte(s))), []byte(s))
	}
	b, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "input")
	put(t, path, b)
	id, err := Install(t.Context(), root, path, root, snapshot.Hash(b))
	if err != nil {
		t.Fatal(err)
	}
	again, err := Install(t.Context(), root, path, root, snapshot.Hash(b))
	if err != nil || again != id {
		t.Fatal("unstable install", err)
	}
	return root, id
}
func pinned(id, text string) Resource {
	r := makeResource(id)
	r.Capture = &Capture{SHA: snapshot.Hash([]byte(text)), Scope: "file", AccessDate: day}
	return r
}
func question(id string) PanelQuery {
	return PanelQuery{IndexID: id, Groups: []string{"A"}, Measures: []string{"open", "closed"}, From: 2024, To: 2025}
}
func TestCoverageAndByteReceipts(t *testing.T) {
	a := "\ufeffyear;area;measure;count;note\r\n2024;A;open;0;\"line\r\n\r\n2\"\r\n2024;A;closed;;\r\n"
	b := "year,area,measure,count\n2025,A,open,3"
	idx := manifest(pinned("r1", a))
	idx.Catalogs[0].Datasets = append(idx.Catalogs[0].Datasets, Dataset{ID: "second", Title: "Updated counts", Identifier: "other", Resources: []Resource{pinned("r2", b)}})
	root, id := fixture(t, idx, a, b)
	q := question(id)
	out, err := answer(t.Context(), root, q)
	if err != nil || out.Status != "partial" || out.Coverage != (Coverage{Requested: 4, Observed: 2, Empty: 1, Missing: 1}) {
		t.Fatal(out, err)
	}
	if len(out.Rows[3].Evidence) != 0 || out.Rows[1].Evidence[0].Record.Record != 2 || *out.Rows[0].Value != 0 || *out.Rows[2].Value != 3 {
		t.Fatal(out)
	}
	for _, c := range out.Rows[:3] {
		e := c.Evidence[0]
		raw := []byte([]string{a, b}[e.Source])
		record := raw[e.Record.Start:e.Record.End]
		if e.Record.Column != "count" || snapshot.Hash(record) != e.Record.SHA256 || snapshot.Hash(raw) != e.FileSHA || strings.HasSuffix(string(record), "\r") {
			t.Fatal(e)
		}
	}
	q.Limit = 1
	q.Offset = 2
	for _, lang := range []string{"ru", "es", "ca", "en"} {
		q.Language = lang
		page, err := answer(t.Context(), root, q)
		if err != nil || page.Text == "" || page.Next == nil || *page.Next != 3 || page.Coverage != out.Coverage || !reflect.DeepEqual(page.Rows[0], out.Rows[2]) {
			t.Fatal(page, err)
		}
	}
	put(t, filepath.Join(root, folder, id, out.Rows[0].Evidence[0].FileSHA), []byte("altered"))
	if _, err := answer(t.Context(), root, q); err == nil {
		t.Fatal("altered file")
	}
}
func TestRefusals(t *testing.T) {
	r := makeResource("id")
	for _, bad := range []string{"http://example.org", "https://user@a.example.org/", "https://127.0.0.1/", "https://a.example.org:8080/", "https://a.example.org/%zz"} {
		if address(bad) {
			t.Fatal("bad URL")
		}
	}
	raw, _ := json.Marshal(manifest(r))
	for _, bad := range []string{string(raw) + "{}", strings.Replace(string(raw), `"kind"`, `"extra":1,"kind"`, 1), strings.Replace(string(raw), `"kind"`, `"kind":"zip","kind"`, 1), strings.Replace(string(raw), `"url"`, `"URL"`, 1), strings.Replace(string(raw), `"kind"`, `"capture":null,"kind"`, 1)} {
		if _, err := decode([]byte(bad)); err == nil {
			t.Fatal("malformed input")
		}
	}
	if (&inventory{index: manifest(r, r)}).validate() == nil {
		t.Fatal("duplicate resource")
	}
	r.Approved = requestKey(r.URL)
	b, _ := json.Marshal(manifest(r))
	dir := t.TempDir()
	f := filepath.Join(dir, "input")
	put(t, f, b)
	for _, pin := range []string{"", strings.Repeat("a", 64)} {
		if _, err := Install(t.Context(), dir, f, "", pin); err == nil {
			t.Fatal("implicit approval")
		}
	}
	r.URL += "?token=forbidden"
	r.Approved = requestKey(r.URL)
	if r.valid(true) {
		t.Fatal("unsafe approval")
	}
	for _, tool := range append(Tools(), Online()) {
		for _, q := range []string{`{"url":"https://example.org/"}`, `{"index_id":null}`, `{"index_id":"../"}`} {
			if _, err := tool.Run(dir, []byte(q)); err == nil {
				t.Fatal(tool.Name, q)
			}
		}
	}
}
func TestConflictAndInsufficientEvidence(t *testing.T) {
	a := "year,area,measure,count\n2024,A,open,1\n"
	for _, tc := range []string{"conflict", "unit", "sample", "prefix", "ambiguous", "same"} {
		t.Run(tc, func(t *testing.T) {
			b := strings.Replace(a, "open,1", "open,2", 1)
			if tc == "same" {
				b = a
			}
			r := pinned("b", b)
			switch tc {
			case "unit":
				r.Annual.Measures[0].Unit = "visits"
			case "sample", "prefix":
				r.Capture.Scope = tc
			case "ambiguous":
				r.Annual.Series = "other"
			}
			root, id := fixture(t, manifest(r, pinned("a", a)), a, b)
			q := question(id)
			q.To = q.From
			q.Measures = []string{"open"}
			out, err := answer(t.Context(), root, q)
			if err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "ambiguous":
				if out.Coverage.Unassessed != 1 || len(out.Choices) != 2 || len(out.Rows) != 0 {
					t.Fatal(out)
				}
			case "conflict", "unit":
				if out.Coverage.Conflicts != 1 || out.Rows[0].Value != nil || len(out.Rows[0].Evidence) != 2 || tc == "unit" && !slices.Contains(out.Issues, "incompatible_units") {
					t.Fatal(out)
				}
			default:
				if out.Status != "covered" || *out.Rows[0].Value != 1 || (tc == "same") != (len(out.Rows[0].Evidence) == 2) {
					t.Fatal(out)
				}
			}
		})
	}
}
func TestAcquisitionRecovery(t *testing.T) {
	var rs []Resource
	for _, id := range []string{"missing", "error", "wrong", "good", "unapproved", "different"} {
		r := makeResource(id)
		if id != "unapproved" {
			r.Approved = requestKey(r.URL)
		}
		if id == "different" {
			r.Annual.Series = "elsewhere"
		}
		rs = append(rs, r)
	}
	root, id := fixture(t, manifest(rs...))
	n := 0
	fetch := func(ctx context.Context, url string, limit int64) ([]byte, error) {
		n++
		if limit != maxTable {
			t.Fatal(limit)
		}
		switch url {
		case rs[0].URL:
			return nil, errors.New("offline 404")
		case rs[1].URL:
			return []byte("Error, please retry"), nil
		case rs[2].URL:
			return []byte("other,count\none,2\n"), nil
		case rs[3].URL:
			return []byte("year,area,measure,count\n2024,A,open,0\n"), nil
		default:
			t.Fatal("unexpected fetch")
			return nil, nil
		}
	}
	q := AcquireQuery{PanelQuery: question(id), DryRun: true}
	q.Series = "counts"
	q.To = q.From
	q.Measures = []string{"open"}
	pre, err := acquire(t.Context(), root, q, fetch)
	if err != nil || n != 0 || len(pre.Attempts) != 4 || pre.Result.NextAction != "preview_acquire_resources" {
		t.Fatal(pre, err)
	}
	q.DryRun = false
	out, err := acquire(t.Context(), root, q, fetch)
	if err != nil || n != 4 || out.Installed != 1 || out.Result.Status != "covered" || out.Result.Request.IndexID == id || out.Attempts[0].State != "rejected" || out.Attempts[2].State != "request_failed" {
		t.Fatal(out, err)
	}
	again, err := answer(t.Context(), root, out.Result.Request)
	if err != nil || !reflect.DeepEqual(out.Result, again) {
		t.Fatal(err)
	}
	old, err := answer(t.Context(), root, q.PanelQuery)
	if err != nil || !reflect.DeepEqual(pre.Result, old) {
		t.Fatal("previous index changed")
	}
	q.PanelQuery = again.Request
	if _, err := acquire(t.Context(), root, q, fetch); err != nil || n != 4 {
		t.Fatal("covered cells fetched again", err)
	}
}
func TestAcquisitionSpacing(t *testing.T) {
	calls := 0
	read := spaced(func(context.Context, string, int64) ([]byte, error) { calls++; return nil, errors.New("source error") }, time.Minute)
	_, _ = read(t.Context(), "https://a.example.org/one", 1)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	_, _ = read(ctx, "https://b.example.org/two", 1)
	if _, e := read(ctx, "https://A.example.org/three", 1); !errors.Is(e, context.DeadlineExceeded) || calls != 2 {
		t.Fatal(e, calls)
	}
}

func TestCatalogComparison(t *testing.T) {
	x := makeResource("new")
	idx := manifest(x)
	old := makeResource("old")
	old.Annual = nil
	idx.Catalogs = append(idx.Catalogs, Catalog{Role: "regional", ID: "listing", AccessDate: day, Datasets: []Dataset{{ID: "facilities", Identifier: "record", Title: "Translated title", Resources: []Resource{old}}}})
	root, id := fixture(t, idx)
	out, err := audit(t.Context(), root, AuditQuery{IndexID: id, DatasetID: "facilities", ChangesOnly: true})
	if err != nil || out.Totals.Different != 1 || len(out.Rows) != 1 || !slices.Equal(out.Rows[0].File.CandidateIDs, []string{"new"}) || out.Rows[0].File.State != "listing_only" {
		t.Fatal(out, err)
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), "https://") {
		t.Fatal("address leaked")
	}
	idx.Catalogs[1].Datasets[0].Identifier = "elsewhere"
	root, id = fixture(t, idx)
	out, err = audit(t.Context(), root, AuditQuery{IndexID: id, ChangesOnly: true})
	if err != nil || out.Totals.Matched != 0 || out.Rows[0].Status != "identifier_mismatch" {
		t.Fatal(out, err)
	}
}
func TestCrosswalk(t *testing.T) {
	city := []byte(`{"success":true,"result":{"count":1,"results":[{"id":"d","name":"slug","title":"Sites","resources":[{"id":"r","format":"CSV","url":"https://city.example.org/dataset/d/resource/r/download"}]}]}}`)
	fed := []byte(`{"results":{"bindings":[{"dataset":{"type":"uri","value":"https://national.example.org/sites"},"title":{"value":"Sites"},"identifier":{"value":"https://city.example.org/dataset/slug"},"link":{"value":"https://city.example.org/dataset/d/resource/r/download"}}]}}`)
	root := t.TempDir()
	put(t, filepath.Join(root, "c"), city)
	put(t, filepath.Join(root, "s"), fed)
	id, err := Federated(t.Context(), root, "https://city.example.org", day, filepath.Join(root, "c"), filepath.Join(root, "s"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := audit(t.Context(), root, AuditQuery{IndexID: id})
	if err != nil || out.Totals.Shared != 1 || out.Totals.Matched != 1 || out.Totals.Different != 0 {
		t.Fatal(out, err)
	}
	if _, err := crosswalk("https://city.example.org", day, []byte(strings.Replace(string(city), "resource/r", "resource/z", 1)), fed); err == nil {
		t.Fatal("inconsistent resource ID")
	}
}
