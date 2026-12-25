package portalcatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func qualitySample(t *testing.T, root, id, body string, limit int) string {
	t.Helper()
	const base = "https://analisi.transparenciacatalunya.cat"
	receipt := func(u string, b []byte) portals.Source {
		return portals.Source{URL: u, Bytes: len(b), AccessDate: "2024-07-01", SHA256: snapshot.Hash(b)}
	}
	req := portals.Request{Portal: "generalitat", DatasetID: id, Limit: limit, Columns: []string{"ine", "year", "amount"}}
	metadata := fmt.Appendf(nil, `{"assetType":"dataset","id":%q,"name":"Rows","attribution":%q,"columns":[{"fieldName":"ine","dataTypeName":"text"},{"fieldName":"year","dataTypeName":"number"},{"fieldName":"amount","dataTypeName":"number"}]}`, id, id)
	u := base + "/api/catalog/v1?domains=analisi.transparenciacatalunya.cat&only=datasets&limit=500&offset=0&order=dataset_id"
	seed := portals.Seed{Portal: req.Portal, DatasetID: id, Route: "socrata", Metadata: metadata, MetadataSource: receipt(u, []byte("bulk:"+id)), Options: []portals.Request{req}}
	p := url.Values{"$order": {":id"}, "$limit": {fmt.Sprint(limit + 1)}, "$offset": {"0"}, "$select": {"ine,year,amount"}}
	src := receipt(base+"/resource/"+id+".json?"+p.Encode(), []byte(body))
	r, err := portals.ReplayExpanded(t.Context(), seed, req, src, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	result, err := portals.SaveSample(t.Context(), root, seed, r, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func TestQualityAssessment(t *testing.T) {
	root := t.TempDir()
	const left = `[{"year":"2022","ine":"08019","amount":"0"},{"year":"2023","ine":"08019","amount":"0"}]`
	const right = `[{"year":"2023","ine":"08019","amount":"0"},{"year":"2022","ine":"08019","amount":"0"}]`
	a := qualitySample(t, root, "abcd-1234", left, 10)
	b := qualitySample(t, root, "efgh-5678", right, 10)
	q := portaljoin.Request{Grain: "year", SameMunicipality: true, Left: portaljoin.Input{SampleID: a}, Right: portaljoin.Input{SampleID: b}}
	assess := func() Quality {
		t.Helper()
		result, err := AssessQuality(t.Context(), root, q)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	r := assess()
	if r.Decision != "candidate_for_review" || r.Relationship.Independence != "unknown" || !r.Left.Complete || r.Left.Total != nil || r.Left.Calendar.Observed != 2 || *r.Compatibility.TotalPairs != 2 || r.Compatibility.Cardinality != "one_to_one" || r.ResultSHA256 != assess().ResultSHA256 {
		t.Fatal(r)
	}
	id := r.ResultSHA256
	r.ResultSHA256 = ""
	raw, err := json.Marshal(r)
	if err != nil || snapshot.Hash(raw) != id {
		t.Fatal(id, err)
	}
	q.Right.SampleID = qualitySample(t, root, "efgh-5678", left, 10)
	r = assess()
	if r.Decision != "needs_review" || r.Relationship.Independence != "shared_evidence" || !slices.Contains(r.Reasons, "shared_data") {
		t.Fatal(r)
	}
	q.Right.SampleID = qualitySample(t, root, "efgh-5678", right, 1)
	r = assess()
	if r.Right.Complete || !r.Right.More || !slices.Contains(r.Reasons, "partial_query") || r.Decision != "needs_review" {
		t.Fatal(r)
	}
	q.RequireComplete = true
	r = assess()
	if r.Decision != "blocked" || r.Compatibility.TotalPairs != nil || r.Right.Calendar != nil || r.Compatibility.Status != "partial_query" {
		t.Fatal(r)
	}
	q.RequireComplete = false
	q.Right.SampleID = b
	q.Grain = "month"
	r = assess()
	if r.Decision != "blocked" || r.Compatibility.Status != "insufficient_precision" || r.Compatibility.TotalPairs != nil {
		t.Fatal(r)
	}
	q.Grain = "year"
	q.Start, q.End = "2018", "2020"
	r = assess()
	if r.Decision != "blocked" || r.Compatibility.Status != "no_eligible_rows" || *r.Compatibility.TotalPairs != 0 || *r.Right.Calendar.Absent != 2 {
		t.Fatal(r)
	}
	q.Start, q.End = "", ""
	q.Right.SampleID = qualitySample(t, root, "efgh-5678", `[{"year":"2023","ine":"08019","amount":"0"},{"year":"2023","ine":"08019","amount":"0"}]`, 10)
	r = assess()
	if r.Right.Duplicates != 1 || !slices.Contains(r.Reasons, "duplicate_projection") || !slices.Contains(r.Reasons, "one_to_many") {
		t.Fatal(r)
	}
	q.Right.SampleID = b
	path := filepath.Join(root, "portal-samples", b+".json")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := AssessQuality(t.Context(), root, q); err == nil {
		t.Fatal("tampered capture accepted")
	}
}
func TestQualityHistoryLineage(t *testing.T) {
	sources := []portals.Source{{URL: "https://example.org/catalog", SHA256: "meta"}, {URL: "https://example.org/count", SHA256: "count"}, {URL: "https://example.org/a", SHA256: "data1"}, {URL: "https://example.org/b", SHA256: "data2"}}
	x := portaljoin.QualityInput{Scope: portaljoin.Scope{Mode: "socrata", Portal: "generalitat", DatasetID: "first", Complete: true, SampleSources: sources, History: &portaljoin.HistoryScope{Resources: 1, Duplicates: 1}},
		HistoryPages: []portals.HistoryPage{{Query: portals.HistoryQuery{Order: "count"}}, {Query: portals.HistoryQuery{Order: "source"}, Rows: 2}, {Query: portals.HistoryQuery{Order: "source", Offset: 2}, Rows: 2}}}
	first := qualitySide(x, nil)
	if !slices.Contains(first.Risks, "live_pagination") || !slices.Contains(first.Risks, "repeated_native_ids") || slices.Contains(first.Risks, "mixed_history") || first.DataPages != 2 {
		t.Fatal(first)
	}
	x.Scope.DatasetID = "second"
	x.HistoryPages[2].Query.Offset = 5
	sources[2], sources[3] = portals.Source{URL: "https://example.org/c", SHA256: "data3"}, portals.Source{URL: "https://example.org/d", SHA256: "data4"}
	second := qualitySide(x, nil)
	r := relationship(first, second)
	if r.Independence != "unknown" || !slices.Equal(r.SharedMetadataDigests, []string{"meta"}) || !slices.Equal(r.SharedCountDigests, []string{"count"}) || len(r.SharedDataDigests) != 0 || !slices.Contains(second.Risks, "mixed_history") {
		t.Fatal(second, r)
	}
	sources[3].ResolvedURL = "https://example.org/a"
	if r = relationship(first, qualitySide(x, nil)); !r.SharedDataURL || r.Independence != "shared_evidence" {
		t.Fatal(r)
	}
}
func TestQualityRejectsUnsupportedInputs(t *testing.T) {
	for _, q := range []portaljoin.Request{
		{Grain: "year", Left: portaljoin.Input{SampleID: "x"}, Right: portaljoin.Input{SampleID: "y"}},
		{Grain: "year", SameMunicipality: true, Left: portaljoin.Input{TableID: "x"}, Right: portaljoin.Input{TableID: "y"}},
	} {
		if _, err := AssessQuality(t.Context(), t.TempDir(), q); err == nil {
			t.Fatal("unsupported input accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := AssessQuality(ctx, t.TempDir(), portaljoin.Request{Grain: "year", SameMunicipality: true, Left: portaljoin.Input{SampleID: "x"}, Right: portaljoin.Input{SampleID: "y"}}); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestQualityProjectedAxesAndProvenance(t *testing.T) {
	a := portaljoin.QualityInput{Scope: portaljoin.Scope{Portal: "idescat", DatasetID: "a/10/22/mun", Mode: "jsonstat_cube", Complete: true, Rows: 5, Query: portals.Request{Columns: []string{"MUN", "YEAR"}}, Pages: []portaljoin.PageInfo{{Sources: []portals.Source{{SHA256: "data1"}}}}}}
	b := a
	b.Scope.DatasetID = "a/10/22/com"
	b.Scope.Pages = []portaljoin.PageInfo{{Sources: []portals.Source{{SHA256: "meta"}, {SHA256: "data2"}}}}
	first, second := qualitySide(a, nil), qualitySide(b, nil)
	rel := relationship(first, second)
	if !slices.Contains(first.Risks, "keys_only") || !rel.SameTable || rel.SameDataset || rel.Independence != "shared_evidence" || first.DataPages != 1 || second.DataPages != 1 {
		t.Fatal(first, second, rel)
	}
	check := &portaljoin.CompatibilitySide{Space: &portaljoin.Candidate{Fields: []string{"lat", "lon"}}, Time: &portaljoin.Candidate{Fields: []string{"year"}}}
	if !onlyAxes([]string{"lat", "lon", "year"}, check) || onlyAxes([]string{"lat", "lon", "year", "amount"}, check) {
		t.Fatal("invalid axis-only detection")
	}
}

func TestQualityDynamicEditionWarning(t *testing.T) {
	p := portaljoin.PageInfo{Sources: []portals.Source{{SHA256: "metadata1"}, {SHA256: "a"}}}
	q := portaljoin.PageInfo{Sources: []portals.Source{{SHA256: "metadata2"}, {SHA256: "b"}}}
	s := qualitySide(portaljoin.QualityInput{Scope: portaljoin.Scope{Portal: "fgc", Mode: "ods_records", Pages: []portaljoin.PageInfo{p, q}}}, nil)
	for _, risk := range []string{"live_pagination", "metadata_changed", "publisher_order"} {
		if !slices.Contains(s.Risks, risk) {
			t.Fatal(s)
		}
	}
}

func TestQualityAOCAnnualGuardPreservesCounts(t *testing.T) {
	const id = "02e60e3b-5a66-4b64-a20d-8f402991085a"
	n := 4
	check := portaljoin.CompatibilityResult{
		Request:    portaljoin.CompatibilityRequest{Mode: "exact", Request: portaljoin.Request{Grain: "day"}},
		TotalPairs: &n, Status: "matched", ResultSHA256: "original",
	}
	a := portaljoin.QualityInput{Scope: portaljoin.Scope{Portal: "aoc", DatasetID: id, Complete: true}, Dataset: portals.Dataset{Publisher: "A"}}
	b := portaljoin.QualityInput{Scope: portaljoin.Scope{Portal: "generalitat", DatasetID: "j6ii-t3w2", Complete: true}, Dataset: portals.Dataset{Publisher: "B"}}
	for _, prefix := range []string{"", "prefix"} {
		a.Scope.SampleID = prefix
		for i, sides := range [][2]portaljoin.QualityInput{{a, b}, {b, a}} {
			got := summarizeQuality(sides, check)
			side := []QualitySide{got.Left, got.Right}[i]
			if got.Decision != "blocked" || !slices.Contains(got.Reasons, "annual_precision_only") ||
				!slices.Contains(side.Risks, "annual_precision_only") || len(side.Review.Cautions) == 0 ||
				got.Compatibility.Status != "matched" || *got.Compatibility.TotalPairs != 4 || got.Compatibility.ResultSHA256 != "original" {
				t.Fatal(got)
			}
		}
	}
	check.Request.Grain = "year"
	if got := summarizeQuality([2]portaljoin.QualityInput{a, b}, check); got.Decision == "blocked" || slices.Contains(got.Reasons, "annual_precision_only") {
		t.Fatal(got)
	}
	check.Request.Grain = "day"
	a.Scope.History = &portaljoin.HistoryScope{Resources: 1}
	check.Status = "insufficient_precision"
	check.TotalPairs = nil
	if got := summarizeQuality([2]portaljoin.QualityInput{a, b}, check); got.Decision != "blocked" || !slices.Equal(got.Reasons, []string{"insufficient_precision"}) || got.Compatibility.TotalPairs != nil {
		t.Fatal(got)
	}
}
