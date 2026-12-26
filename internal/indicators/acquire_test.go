package indicators

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestAcquireDirectionalLink(t *testing.T) {
	a, b := freshnessMarkers("2024-06-01", "2024-06-02")
	entries := []SemanticSource{
		{Reference: Reference{Portal: "aoc", Publisher: "Ajuntament de Vila", Dataset: "down", Title: "Consum electric", Date: "2024-06-11"}, Availability: "sampled", indexed: &portalcatalog.Entry{Route: "ckan_datastore"}, Documentation: a.d, Edition: a.edition},
		{Reference: Reference{Portal: "generalitat", Publisher: "Regional", Dataset: "up", Title: "Consum electric", URL: "https://portal.example.org/d/up", Date: "2024-06-11"}, Availability: "sampled", indexed: &portalcatalog.Entry{Route: "socrata"}, Documentation: b.d, Edition: b.edition},
	}
	for i := range entries {
		entries[i].names([]string{"consum_kwh"})
	}
	pair, why := linkedPair(entries, "vila", "consumption")
	if why != "" || len(pair) != 2 {
		t.Fatal(why)
	}
	if _, why = linkedPair(entries, "another", "consumption"); why == "" {
		t.Fatal("guessed a municipality")
	}
	if _, why = linkedPair(append(entries, entries[0]), "vila", "consumption"); why != "ambiguous_municipal_sources" {
		t.Fatal(why)
	}
	entries[1].Title = "Consum de gas natural"
	if _, why = linkedPair(entries, "vila", "consumption"); why == "" {
		t.Fatal("accepted gas as electricity")
	}
	entries[1].Title = "Consum electric"
	a.d.Upstream[0].Field = "resources[1].original_url"
	if _, why = linkedPair(entries, "vila", "consumption"); why != "unverified_resource_link" {
		t.Fatal(why)
	}
	a.d.Upstream = nil
	if _, why = linkedPair(entries, "vila", "consumption"); why == "" {
		t.Fatal("accepted title without lineage")
	}
}

func TestAcquireProjectionAndPublishedFilters(t *testing.T) {
	s := &SemanticSource{Reference: Reference{Portal: "aoc"}}
	cols := []string{"any", "cdmun", "municipi", "codi_sector", "descripcio_sector", "consum_kwh", "observacions"}
	fields := make([]portals.Field, len(cols))
	for i, f := range cols {
		fields[i].Name = f
	}
	page, reason := acquisitionProjection(s, "consumption", fields)
	if reason != "" || !slices.Equal(page.Columns, cols) {
		t.Fatal(page, reason)
	}
	for _, bad := range [][]portals.Field{fields[:len(fields)-1], append(fields, portals.Field{Name: "person"}), append(fields, portals.Field{Name: "ANY"})} {
		if _, why := acquisitionProjection(s, "consumption", bad); why == "" {
			t.Fatal("unexpected projection")
		}
	}
	for _, test := range []struct {
		code       any
		key, value string
	}{{"01234", "cdmun", "01234"}, {"1234", "municipi", "Vila, l'"}} {
		local := acquisitionPlan{base: portals.Result{Rows: []map[string]any{{"cdmun": test.code, "municipi": "Vila, l'"}}}, page: page}
		region := acquisitionPlan{page: page}
		if why := municipalityFilter(&local, &region, "consumption", "l vila"); why != "" || region.page.Filters[test.key] != test.value {
			t.Fatal(why, region.page.Filters)
		}
		local.base.Rows = append(local.base.Rows, map[string]any{"cdmun": test.code, "municipi": "Other"})
		if why := municipalityFilter(&local, &region, "consumption", "l vila"); why != "municipality_not_verified" {
			t.Fatal(why)
		}
	}
}

func TestAcquirePageBounds(t *testing.T) {
	a := acquisitionPlan{page: portals.ExpansionPage{Limit: 500}, saved: map[int]portals.Result{1000: {More: true}}}
	if next, n := a.next(); next.Offset != 0 || n != 3 {
		t.Fatal(next, n)
	}
	if why := pending([]acquisitionPlan{a, a}, 5); why != "page_budget_exceeded" {
		t.Fatal(why)
	}
	a.saved[0] = portals.Result{More: true}
	a.saved[1500] = portals.Result{}
	if next, n := a.next(); next.Offset != 500 || n != 1 {
		t.Fatal(next, n)
	}
	a.saved[500] = portals.Result{More: true}
	if why := pending([]acquisitionPlan{a}, 0); why != "" {
		t.Fatal(why)
	}
	a.saved[3500] = portals.Result{More: true}
	if why := pending([]acquisitionPlan{a}, 16); why != "candidate_page_limit" {
		t.Fatal(why)
	}
	if structuralFailure([]string{"no_candidate_covers_target", "conflicting_target_values"}) != "" || structuralFailure([]string{"partial_query"}) == "" {
		t.Fatal("verification policy")
	}
	for _, n := range []int{-1, 17} {
		if _, err := (library{}).acquire(t.Context(), t.TempDir(), AcquireQuery{MaxPages: n}, nil, time.Now); err == nil {
			t.Fatal("invalid budget")
		}
	}
}

// Replay a saved multi-page pair through the entire acquisition path. All
// operations use a private copy and the supplied reader performs no network I/O.
func TestAcquireRecordedPages(t *testing.T) {
	from := os.Getenv("CIVIC_ACQUISITION_STORE")
	question := os.Getenv("CIVIC_ACQUISITION_QUESTION")
	if from == "" || question == "" {
		t.Skip("set CIVIC_ACQUISITION_STORE and CIVIC_ACQUISITION_QUESTION for a complete multi-page municipal pair")
	}
	ctx, root, e := t.Context(), t.TempDir(), library{}
	q := AcquireQuery{FindQuery: FindQuery{Question: question}}
	original, err := e.findSource(ctx, from, q.FindQuery)
	if err != nil || original.Selection == nil || len(original.Selection.Rows) != 2 {
		t.Fatal(err, original.Reasons)
	}
	for _, name := range []string{"portal-catalogs", "source-directories"} {
		if err := os.CopyFS(filepath.Join(root, name), os.DirFS(filepath.Join(from, name))); err != nil {
			t.Fatal(err)
		}
	}
	records := map[string]string{}
	var day time.Time
	for _, c := range original.Selection.Rows {
		if len(c.SampleIDs) < 3 {
			t.Fatal("fixture requires at least three pages per candidate")
		}
		for _, id := range c.SampleIDs {
			p, err := portals.ReadSample(ctx, from, id)
			if err != nil {
				t.Fatal(err)
			}
			records[p.Sources[1].URL] = id
			day, err = time.Parse(time.DateOnly, p.Sources[1].AccessDate)
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, m := range original.Matches {
			if m.ID == c.ID {
				if _, err := portals.CopyCapture(ctx, from, root, m.Capture); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	now := func() time.Time { return day }
	calls, failAt := 0, 2
	replay := func(ctx context.Context, store, stage, id string, page portals.ExpansionPage) (portals.ExpansionReceipt, error) {
		calls++
		if calls == failAt {
			return portals.ExpansionReceipt{}, fail("rate_limited", "private diagnostic")
		}
		r, err := new(portals.Engine).ExpandOne(ctx, store, id, page, false)
		if err != nil {
			t.Fatal(err)
		}
		sid, ok := records[r.URL]
		if !ok {
			t.Fatal("unexpected page", r.URL)
		}
		p, err := portals.CopySample(ctx, from, stage, sid)
		if err != nil || !reflect.DeepEqual(r.Request, p.Request) {
			t.Fatal(err, r.Request)
		}
		r.DryRun, r.SampleID, r.Receipt, r.Rows, r.More = false, sid, &p.Sources[1], len(p.Rows), p.More
		return r, nil
	}
	run := func() Acquisition {
		calls = 0
		o, err := e.acquire(ctx, root, q, replay, now)
		if err != nil {
			t.Fatal(err)
		}
		if files, _ := filepath.Glob(filepath.Join(root, ".acquire-*")); len(files) != 0 {
			t.Fatal("staging leaked")
		}
		return o
	}
	q.DryRun = true
	if o := run(); o.Status != "planned" || len(o.Pages) != 2 || calls != 0 {
		t.Fatal(o.Status, o.Reasons, calls)
	}
	q.DryRun = false
	q.MaxPages = 1
	if o := run(); calls != 0 || !slices.Contains(o.Reasons, "page_budget_exceeded") {
		t.Fatal(o.Reasons, calls)
	}
	q.MaxPages = 16
	if o := run(); o.Installed != 0 || o.FailureCode != "rate_limited" || calls != 2 || o.SelectedID != "" {
		t.Fatal(o.Status, o.Reasons, calls)
	}
	if _, err := os.Lstat(filepath.Join(root, "portal-samples")); !os.IsNotExist(err) {
		t.Fatal("partial installation")
	}
	failAt = 0
	if o := run(); o.Installed != len(records) || calls != len(records) || o.Result.Selection == nil || o.Result.Selection.Digest != original.Selection.Digest {
		t.Fatal(o.Reasons, calls)
	}
	if o := run(); calls != 0 || o.Reused != len(records) || o.Installed != 0 {
		t.Fatal(o.Reasons, calls)
	}
	for i := range 3 {
		sid := original.Selection.Rows[0].SampleIDs[i]
		path := filepath.Join(root, "portal-samples", sid+".json")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			day = day.AddDate(0, 0, 1)
			if o := run(); calls != 0 || !slices.Contains(o.Reasons, "different_access_days") {
				t.Fatal(o.Reasons, calls)
			}
			day = day.AddDate(0, 0, -1)
		}
		q.MaxPages = 1
		if o := run(); calls != 1 || o.Installed != 1 || o.Pages[0].SampleID != sid || o.Result.Selection == nil || o.Result.Selection.Digest != original.Selection.Digest {
			t.Fatal(i, o.Reasons, calls)
		}
	}
}
