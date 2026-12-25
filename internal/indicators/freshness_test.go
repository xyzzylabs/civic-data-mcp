package indicators

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

func TestPublisherClockRanges(t *testing.T) {
	for _, tc := range []struct{ raw, kind, lo, hi string }{
		{"2024-02-29", "date_only", "2024-02-28T10:00:00Z", "2024-03-01T13:59:59.999999999Z"},
		{"2024-03-31 02:15:00.123", "zone_unspecified", "2024-03-30T12:15:00.123Z", "2024-03-31T16:15:00.123Z"},
		{"2024-10-27T02:30:00+0200", "zoned", "2024-10-27T00:30:00Z", "2024-10-27T00:30:00Z"},
		{"2024-01-01T00:00:00-14:00", "zoned", "2024-01-01T14:00:00Z", "2024-01-01T14:00:00Z"},
	} {
		got := publisherClock(tc.raw)
		if got.kind != tc.kind || got.low.UTC().Format(time.RFC3339Nano) != tc.lo || got.high.UTC().Format(time.RFC3339Nano) != tc.hi {
			t.Errorf("%s produced %+v", tc.raw, got)
		}
	}
	for _, raw := range []string{"", "2024-02-30", "0000-01-01", "2024-07-12T23:59:60Z", "2024-12-01T12:01:02+03:60", "2024-12-01T12:01:02-0360", "2024-12-01T12:01:02+14:01", "2024-12-01T12:01:02-00:00", "2024-12-01T12:01:02,2Z"} {
		if got := publisherClock(raw); got.kind != "invalid" || !got.low.IsZero() || !got.high.IsZero() {
			t.Errorf("accepted %q: %+v", raw, got)
		}
	}
}

func TestEditionResourceIdentity(t *testing.T) {
	row := sourcedir.Row{Resources: 2, Revisions: []sourcedir.Revision{
		{Field: "metadata_modified", Kind: "metadata", Value: "2024-06-11"},
		{Field: "resources[0].last_modified", Kind: "resource", ResourceID: "a", Value: "2024-06-09"},
		{Field: "resources[1].last_modified", Kind: "resource", ResourceID: "b", Value: "2024-06-01"},
	}}
	if got := edition(row, ""); got.Data != nil || got.Reason != "unselected_resource" {
		t.Fatal("chose a resource implicitly", got)
	}
	if got := edition(row, "c"); got.Data != nil || got.Metadata == nil || got.Reason != "missing" {
		t.Fatal(got)
	}
	if got := edition(row, "b"); got.Data == nil || got.Data.ResourceID != "b" || got.Data.Value != "2024-06-01" || got.Reason != "date_only" {
		t.Fatal(got)
	}
	row.Resources = 1
	row.Revisions = row.Revisions[:2]
	if got := edition(row, ""); got.Data == nil || got.Resource != "a" {
		t.Fatal("lost sole resource", got)
	}
	row.Revisions = append(row.Revisions, row.Revisions[1], row.Revisions[1])
	if got := edition(row, "a"); got.Data != nil || got.Reason != "ambiguous" {
		t.Fatal(got)
	}
	n := 0
	processing := edition(sourcedir.Row{Records: &n, Revisions: []sourcedir.Revision{
		{Field: "metas.default.metadata_processed", Kind: "metadata", Value: "2024-06-11"},
		{Field: "metas.default.data_processed", Kind: "unknown", Value: "2024-06-10"},
	}}, "")
	if processing.Data != nil || processing.Records == nil || *processing.Records != 0 || len(processing.Other) != 1 || processing.Metadata == nil {
		t.Fatal(processing)
	}
}

func freshnessMarkers(copyDate, sourceDate string) (docMarker, docMarker) {
	marker := func(id string, rev sourcedir.Revision, links ...sourcedir.DatasetLink) docMarker {
		return indexDoc(SemanticSource{
			Reference:     Reference{Portal: "portal.example.org", Dataset: id},
			Documentation: &SourceDocumentation{Date: "2024-06-11", Upstream: links},
			Edition:       edition(sourcedir.Row{Resources: 1, Revisions: []sourcedir.Revision{rev}}, ""),
		})
	}
	return marker("down", sourcedir.Revision{Field: "resources[0].last_modified", Value: copyDate, Kind: "resource", ResourceID: "r"},
			sourcedir.DatasetLink{Field: "resources[0].original_url", ID: "up", Host: "portal.example.org"}),
		marker("up", sourcedir.Revision{Field: "resource.data_updated_at", Kind: "data", Value: sourceDate})
}

func TestFreshnessClockComparisons(t *testing.T) {
	for _, tc := range []struct {
		copyDate, sourceDate, status, reason string
		lo, hi                               int64
	}{
		{"2024-01-01T00:00:00.001Z", "2024-01-01T01:00:00Z", "potentially_stale", "", 0, 1},
		{"2024-01-01T00:00:00Z", "2024-01-01T01:00:00.001Z", "potentially_stale", "", 1, 2},
		{"2024-01-01T00:00:00", "2024-01-03T00:00:00Z", "potentially_stale", "", 34, 62},
		{"2024-01-01", "2024-01-04", "potentially_stale", "", 20, 124},
		{"2024-01-01T00:00:00", "2024-01-01T14:00:00Z", "unknown", "overlapping_clock_ranges", 0, 0},
		{"2024-01-01", "2024-01-03", "unknown", "overlapping_clock_ranges", 0, 0},
		{"2024-01-01T00:00:00Z", "2024-01-01T01:00:00+01:00", "same_timestamp", "", 0, 0},
		{"2024-01-01T00:00:01Z", "2024-01-01T01:00:00+01:00", "downstream_newer", "", 0, 0},
		{"2024-01-01T00:00:00+03:60", "2024-01-04", "unknown", "invalid_clock", 0, 0},
		{"2024-01-01", "2024-06-15", "unknown", "future_timestamp", 0, 0},
		{"2024-01-01", "2024-06-12T14:00:00Z", "unknown", "future_timestamp", 0, 0},
		{"2024-06-12T13:59:59.999999999Z", "2024-01-01", "downstream_newer", "", 0, 0},
		{"2024-06-15", "2024-01-01", "unknown", "future_timestamp", 0, 0},
	} {
		a, b := freshnessMarkers(tc.copyDate, tc.sourceDate)
		for _, down := range []string{"left", "right"} {
			f := freshness(a, b, matchDocs(a, b))
			if f == nil || f.Status != tc.status || f.Reason != tc.reason || f.Downstream != down || f.Copy == nil || f.Original == nil || f.Copy.Value != tc.copyDate || f.Original.Value != tc.sourceDate {
				t.Fatalf("%+v %s: %+v", tc, down, f)
			}
			if tc.status == "potentially_stale" {
				if f.MinimumHours == nil || f.MaximumHours == nil || *f.MinimumHours != tc.lo || *f.MaximumHours != tc.hi {
					t.Fatalf("lag bounds for %+v: %+v", tc, f)
				}
			} else if f.MinimumHours != nil || f.MaximumHours != nil {
				t.Fatal("lag for unordered or newer copy", f)
			}
			a, b = b, a
		}
	}
}

func TestFreshnessGuards(t *testing.T) {
	a, b := freshnessMarkers("2024-01-01", "2024-04-04")
	if freshness(a, b, nil) != nil || freshness(a, b, &PairDocumentation{}) != nil || freshness(a, b, &PairDocumentation{Link: "shared_reference"}) != nil {
		t.Fatal("assigned direction without a direct reference")
	}
	check := func(reason string) {
		t.Helper()
		if f := freshness(a, b, matchDocs(a, b)); f == nil || f.Status != "unknown" || f.Reason != reason || f.MinimumHours != nil || f.MaximumHours != nil {
			t.Fatal(reason, f)
		}
	}
	b.links = map[docKey]string{a.key: "url"}
	check("circular_reference")
	b.links = nil
	a.links[b.key] = "resources[1].original_url"
	check("reference_on_other_resource")
	a.links[b.key] = "url"
	b.d.Date = "2024-06-10"
	check("different_metadata_days")
	b.d.Date = a.d.Date
	b.edition = edition(sourcedir.Row{Revisions: []sourcedir.Revision{{Field: "resource.metadata_updated_at", Kind: "metadata", Value: "2024-04-04"}, {Field: "resource.updatedAt", Kind: "unknown", Value: "2024-04-04"}}}, "")
	check("no_unambiguous_data_clock")
	a.d.Status = "conflict"
	check("missing_or_conflicting_metadata")
}

func TestFreshnessPinnedCatalog(t *testing.T) {
	root, tools := t.TempDir(), registered(t)
	const day = "2024-06-11"
	const host = "https://analisi.transparenciacatalunya.cat"
	const wrapper = `{"success":true,"result":{"count":2,"results":[
        {"id":"a","url":"` + host + `/d/abcd-1234","metadata_modified":"2024-06-10","resources":[{"id":"r","last_modified":"2024-06-01T00:00:00Z","datastore_active":true,"url":"` + host + `/resource/abcd-1234.csv?$query=SELECT%20omitted_query_text"}]},
        {"id":"b","url":"` + host + `/d/abcd-1234","metadata_modified":"2024-06-10"}
    ]}}`
	const original = `{"resultSetSize":1,"results":[{"resource":{"id":"abcd-1234","data_updated_at":"2024-06-08T00:00:00Z","metadata_updated_at":"2024-06-09"}}]}`
	local := addDirectory(t, root, wrapper, day)
	path := filepath.Join(t.TempDir(), "source.json")
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	upstream, err := sourcedir.Install(t.Context(), root, path, host+"/api/catalog/v1", day, snapshot.Hash([]byte(original)), false)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := portalcatalog.Install(root, portalcatalog.Assemble([]portalcatalog.Entry{
		{Portal: "city", DatasetID: "a", Title: "Electricity", URL: "https://data.example.org/a", AccessDate: day, Status: "metadata_only"},
		{Portal: "city", DatasetID: "b", Title: "Waste", URL: "https://data.example.org/b", AccessDate: day, Status: "metadata_only"},
		{Portal: "region", DatasetID: "abcd-1234", Title: "Region", URL: host + "/resource/abcd-1234.csv", AccessDate: day, Status: "metadata_only"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{CatalogID: rec.CatalogID, Directories: []string{local, upstream.ID}}
	call := func(op string, q any) any {
		t.Helper()
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		return tools.call(t, root, op, string(raw))
	}
	page := call("semantic_catalog", SemanticQuery{Scope: scope, Portal: "region"}).(SemanticPage)
	if len(page.Rows) != 1 || page.Rows[0].Edition == nil || page.Rows[0].Edition.Reason != "zoned" {
		t.Fatal(page)
	}
	q := AuditQuery{Scope: scope, Left: page.Rows[0].ID, FreshnessStatus: "potentially_stale"}
	audit := func() Audit { return call("audit_equivalence", q).(Audit) }
	result := audit()
	if !result.Request.LinkedOnly || result.Total != 1 || len(result.Rows) != 1 || result.Summary.Freshness["potentially_stale"] != 1 || result.Summary.Freshness["unknown"] != 1 || result.Digest == "" || audit().Digest != result.Digest {
		t.Fatal(result)
	}
	f := result.Rows[0].Freshness
	if f == nil || f.Downstream != "right" || f.MinimumHours == nil || *f.MinimumHours != 168 || f.Copy == nil || f.Copy.ResourceID != "r" || f.ValueEvidence != "" {
		t.Fatal(f)
	}
	if f.DistributionKind != "upstream_api" || f.DatastoreActive == nil || !*f.DatastoreActive {
		t.Fatal("lost direct resource target", f)
	}
	encoded, err := json.Marshal(result)
	if err != nil || strings.Contains(string(encoded), "omitted_query_text") {
		t.Fatal("leaked resource URL query", err)
	}
	q.FreshnessStatus = "unknown"
	if a := audit(); a.Total != 1 || a.Rows[0].Right.Dataset != "b" || a.Rows[0].Freshness.Reason != "no_unambiguous_data_clock" || a.Rows[0].Freshness.DistributionKind != "unknown" || a.Rows[0].Freshness.DatastoreActive != nil {
		t.Fatal(a)
	}
	q.FreshnessStatus = "downstream_newer"
	if a := audit(); a.Total != 0 || a.Summary.SourceLinks != 2 {
		t.Fatal(a)
	}
	q.FreshnessStatus = "confirmed_stale"
	bad, _ := json.Marshal(q)
	if _, err := tools["audit_equivalence"].Run(root, bad); err == nil {
		t.Fatal("accepted unsupported freshness filter")
	}
}
