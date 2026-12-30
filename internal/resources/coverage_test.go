package resources

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestMixedLayoutsAndDiscovery(t *testing.T) {
	a := "\ufeffyear;area;open;closed\r\n2024;A;4;0\r\n"
	b := "year,area,measure,count\n2025,A,open,3\n2025,A,closed,2\n"
	wide := pinned("wide", a)
	wide.Annual.Metric, wide.Annual.Value = "", ""
	root, id := fixture(t, manifest(wide, pinned("long", b)), a, b)
	listing, err := audit(t.Context(), root, AuditQuery{})
	if err != nil || !slices.Equal(listing.Indexes, []string{id}) {
		t.Fatal(listing, err)
	}
	details, err := audit(t.Context(), root, AuditQuery{IndexID: id, DatasetID: "facilities"})
	if err != nil || len(details.Rows) != 2 {
		t.Fatal(details, err)
	}
	for _, d := range details.Rows {
		if d.File.Profile == nil || d.File.Profile.Observed != 2 || d.File.Profile.TotalGroups != 1 {
			t.Fatal("missing measured profile")
		}
	}
	out, err := answer(t.Context(), root, question(id))
	if err != nil || out.Status != "covered" || out.Coverage.Observed != 4 {
		t.Fatal(out, err)
	}
	for i, want := range []int{4, 0, 3, 2} {
		cell := out.Rows[i]
		if *cell.Value != want || len(cell.Evidence) != 1 {
			t.Fatal(cell)
		}
		loc := cell.Evidence[0].Record
		if i < 2 && loc.Column != cell.Measure || i >= 2 && loc.Column != "count" {
			t.Fatal(loc)
		}
	}
	dir := filepath.Join(root, folder, id)
	put(t, filepath.Join(dir, "index.json"), []byte("{}"))
	if _, err := answer(t.Context(), root, question(id)); err == nil {
		t.Fatal("altered resource index accepted")
	}
}
func TestNoImplicitRepair(t *testing.T) {
	ctx := t.Context()
	header := "year,area,measure,count\n"
	for _, tc := range []struct{ name, data string }{
		{"html", "<html>unexpected, data</html>"},
		{"maintenance", "Error, please retry"},
		{"changed_fields", "other,columns\n1,2\n"},
		{"ambiguous", header + "2024,A,open,1\n2024,A,open,2"},
		{"fraction", header + "2024,A,open,1.3"},
		{"other_place", header + "2024,B,open,1"},
		{"other_period", header + "2023,A,open,2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := makeResource("approved")
			r.Approved = requestKey(r.URL)
			root, id := fixture(t, manifest(r))
			q := AcquireQuery{PanelQuery: question(id)}
			out, err := acquire(ctx, root, q, func(context.Context, string, int64) ([]byte, error) { return []byte(tc.data), nil })
			if err != nil || out.Installed != 0 || out.Result.Status != "blocked" || len(out.Attempts) != 1 || out.Result.Coverage.Observed != 0 {
				t.Fatal(out, err)
			}
			if files, err := os.ReadDir(filepath.Join(root, folder)); err != nil || len(files) != 1 {
				t.Fatal("failed acquisition wrote a release")
			}
		})
	}
}
func TestBudgetsBeforeIO(t *testing.T) {
	var candidates []Resource
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		r := makeResource(id)
		r.Approved = requestKey(r.URL)
		candidates = append(candidates, r)
	}
	root, id := fixture(t, manifest(candidates...))
	q := question(id)
	if _, err := acquire(t.Context(), root, AcquireQuery{PanelQuery: q}, nil); err == nil {
		t.Fatal("excessive fetch budget")
	}
	for _, edit := range []func(*PanelQuery){
		func(q *PanelQuery) { q.Groups = []string{"A", "A"} },
		func(q *PanelQuery) { q.From = 1899 },
		func(q *PanelQuery) { q.To = 2101 },
		func(q *PanelQuery) { q.Limit = 21 },
		func(q *PanelQuery) { q.Offset = 5 },
		func(q *PanelQuery) { q.Measures = nil },
	} {
		bad := q
		edit(&bad)
		if _, err := answer(t.Context(), root, bad); err == nil {
			t.Fatal("invalid panel query accepted")
		}
	}
	if requestKey("https://a.example.org/a?x=1#title") != snapshot.Hash([]byte("https://a.example.org/a?x=1")) {
		t.Fatal("unexpected normalization")
	}
}
