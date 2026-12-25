package portalcatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Construct an ordinary first-page receipt using the published Socrata
// adapter in offline replay mode. No live server or prior store is needed.
func expansionFixture(t *testing.T, root, cache, id string) (Entry, string) {
	t.Helper()
	const rows = `[{"year":"2022","ine":"08019"},{"year":"2023","ine":"08019"}]`
	sample := qualitySample(t, cache, id, rows, 1)
	p, err := portals.ReadSample(t.Context(), cache, sample)
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Metadata, Data []byte
		Seed           portals.Seed
	}
	b, err := os.ReadFile(filepath.Join(cache, "portal-samples", sample+".json"))
	if err != nil || json.Unmarshal(b, &rec) != nil {
		t.Fatal("missing sample fixture")
	}
	type input struct {
		portals.Source
		Data []byte `json:"data"`
	}
	p.Version = "portal-page/v1"
	result, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"version": p.Version, "request": p.Request, "result_sha256": snapshot.Hash(result), "inputs": []input{{p.Sources[0], rec.Metadata}, {p.Sources[1], rec.Data}}})
	if err != nil {
		t.Fatal(err)
	}
	cid := snapshot.Hash(raw)
	folder := filepath.Join(root, "portal-pages")
	if err = os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(folder, cid+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	seed, err := portals.ExpansionSeed(t.Context(), root, cid)
	if err != nil {
		t.Fatal(err)
	}
	f, err := Profile(p)
	if err != nil {
		t.Fatal(err)
	}
	entry := Entry{Portal: p.Portal, DatasetID: id, Status: "sampled", CaptureID: cid, Profile: &f, Rows: 1, More: true}
	entry.Modes = Modes(entry, entry)
	if !slices.Contains(entry.Modes, "municipality_time") {
		t.Fatal(entry.Modes)
	}
	req := p.Request
	req.Limit = 5
	req.Columns = []string{"ine", "year"}
	u, err := url.Parse(p.Sources[1].URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("$select", "ine,year")
	q.Set("$limit", "6")
	u.RawQuery = q.Encode()
	src := p.Sources[1]
	src.URL = u.String()
	prefix, err := portals.ReplayExpanded(t.Context(), seed, req, src, rec.Data)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := portals.SaveSample(t.Context(), cache, seed, prefix, rec.Data)
	if err != nil {
		t.Fatal(err)
	}
	return entry, sid
}

func TestExpansionOfflineEndToEnd(t *testing.T) {
	root, dst, matrix, cache := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	ctx := t.Context()
	entries := []Entry{}
	var journal strings.Builder
	for i := 1; i <= 3; i++ {
		e, sid := expansionFixture(t, root, filepath.Join(cache, "store"), "abcd-123"+strconv.Itoa(i))
		entries = append(entries, e)
		fmt.Fprintf(&journal, "{\"capture_id\":%q,\"sample_id\":%q}\n", e.CaptureID, sid)
	}
	if err := os.WriteFile(filepath.Join(cache, "journal.ndjson"), []byte(journal.String()), 0600); err != nil {
		t.Fatal(err)
	}
	index, err := Install(root, Assemble(entries))
	if err != nil {
		t.Fatal(err)
	}
	m, err := VerifyCatalog(ctx, root, matrix, MatrixRequest{CatalogID: index.CatalogID, Radius: 25})
	if err != nil {
		t.Fatal(err)
	}
	q := ExpansionRequest{MatrixID: m.MatrixID, MaxPages: 3, PageSize: 5}
	cold, err := ExpandCatalog(ctx, root, matrix, dst, "", q, false)
	if err != nil || cold.CompleteSources != 0 || cold.Stops["offline"] != 3 || cold.Checks != 3 {
		t.Fatal(cold, err)
	}
	q.PreviousID = cold.ExpansionID
	x, err := ExpandCatalog(ctx, root, matrix, dst, cache, q, false)
	if err != nil || x.Sources != 3 || x.InitialRows != 3 || x.Rows != 6 || x.Checks != 3 || x.Requests != 0 || x.CompleteSources != 3 || x.Modes["municipality_time"].Complete != 3 {
		t.Fatal(x, err)
	}
	y, err := ReplayExpansion(ctx, dst, matrix, x.ExpansionID)
	if err != nil || !reflect.DeepEqual(x, y) {
		t.Fatal(y, err)
	}
	query := ExpansionQuery{ExpansionID: x.ExpansionID, Limit: 1, CompleteOnly: true, CaptureID: entries[0].CaptureID}
	p, err := ReadExpansion(ctx, dst, query)
	if err != nil || p.Total != 2 || len(p.Checks) != 1 || *p.NextOffset != 1 || *p.Checks[0].Pairs != 2 || p.Checks[0].InitialPairs != 1 {
		t.Fatal(p, err)
	}
	result, err := AssessQuality(ctx, dst, p.Checks[0].Assessment)
	if err != nil || result.ResultSHA256 != p.Checks[0].QualitySHA {
		t.Fatal(result, err)
	}
	query.Offset = 1
	next, err := ReadExpansion(ctx, dst, query)
	if err != nil || next.NextOffset != nil || next.Checks[0].Right == p.Checks[0].Right {
		t.Fatal(next, err)
	}
	q.MaxRequests = 1
	if _, err := ExpandCatalog(ctx, root, matrix, dst, cache, q, false); err == nil {
		t.Fatal("network allowed offline")
	}
	path := filepath.Join(dst, "portal-samples", p.Checks[0].Assessment.Left.SampleID+".json")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReplayExpansion(ctx, dst, matrix, x.ExpansionID); err == nil {
		t.Fatal("accepted altered sample")
	}
	report := filepath.Join(dst, expansionFolder, x.ExpansionID+".json")
	if err := os.Chmod(report, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(report, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadExpansion(ctx, dst, query); err == nil {
		t.Fatal("accepted altered report")
	}
}

func TestExpansionGuardrails(t *testing.T) {
	a := portals.Result{Rows: []map[string]any{{"x": "00", "amount": 42}}}
	b := portals.Result{Rows: []map[string]any{{"x": "00"}, {"x": "01"}}}
	if !samePrefix(a, b, []string{"x"}) || samePrefix(a, b, nil) {
		t.Fatal("projection mismatch")
	}
	filtered := b
	filtered.Request.Filters = map[string]string{"x": "00"}
	if samePrefix(a, filtered, []string{"x"}) {
		t.Fatal("accepted a filtered sample as a catalogue prefix")
	}
	b.Rows[0]["x"] = "0"
	if samePrefix(a, b, []string{"x"}) {
		t.Fatal("changed prefix")
	}
	for _, q := range []ExpansionQuery{{Limit: 21}, {ExpansionID: "../bad"}, {Mode: "time"}, {Offset: -1}, {Decision: "approved"}} {
		if _, err := ReadExpansion(t.Context(), t.TempDir(), q); err == nil {
			t.Fatal(q)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadExpansion(ctx, t.TempDir(), ExpansionQuery{}); err == nil {
		t.Fatal("ignored cancellation")
	}
}

type expansionStub struct {
	*portals.Engine
	queries []portals.HistoryQuery
	count   int
}

func (s *expansionStub) CaptureHistory(_ context.Context, _ string, _ portals.Result, q portals.HistoryQuery) (portals.HistoryPage, error) {
	s.queries = append(s.queries, q)
	page := portals.HistoryPage{Query: q}
	switch {
	case q.Order == "count":
		page.Total = &s.count
	case q.Offset > 0:
		page.Rows, page.Source.SHA256 = q.Limit, strings.Repeat("b", 64)
	case q.Limit > 2:
		return page, fail("budget_exceeded", "test page too large")
	default:
		return page, fail("rate_limited", "stop")
	}
	return page, nil
}
func TestExpansionAdaptivePagingAndDrift(t *testing.T) {
	ctx := t.Context()
	base := portals.Result{Mode: "socrata", Portal: "generalitat", More: true, Request: portals.Request{Portal: "generalitat", DatasetID: "abcd-1234", Columns: []string{"ine", "year"}, Limit: 5}, Sources: []portals.Source{{}, {URL: "https://analisi.transparenciacatalunya.cat/resource/abcd-1234.json?x=y"}}, Rows: make([]map[string]any, 5)}
	shortened := base
	shortened.More = false
	if samePrefix(base, shortened, base.Request.Columns) {
		t.Fatal("accepted a truncated prefix")
	}
	stub := &expansionStub{count: 24}
	e := expander{request: ExpansionRequest{MaxPages: 3}, engine: stub, left: 3}
	var s ExpansionSource
	if err := e.extend(ctx, &s, base, nil); err != nil {
		t.Fatal(err)
	}
	want := []portals.HistoryQuery{{Order: "count", Limit: 1}, {Order: "source", Limit: 5}, {Order: "source", Limit: 2}}
	if !reflect.DeepEqual(stub.queries, want) || s.Stop != "rate_limited" || len(s.Calls) != 3 || e.left != 0 {
		t.Fatalf("calls=%+v source=%+v", stub.queries, s)
	}
	prior := portals.HistoryPage{Query: portals.HistoryQuery{Order: "source", Offset: 5, Limit: 5}, Rows: 5}
	prior.Source.SHA256 = strings.Repeat("a", 64)
	if ok, err := e.boundary(ctx, &s, base, prior); err != nil || ok || s.Stop != "request_budget" || len(stub.queries) != 3 {
		t.Fatalf("budget %v %+v", err, s)
	}
	e.left = 2
	if ok, err := e.boundary(ctx, &s, base, prior); err != nil || ok || s.Stop != "boundary_changed" || stub.queries[3] != prior.Query {
		t.Fatalf("boundary %v %+v", err, s)
	}
	previousTotal := 23
	base.Total = &previousTotal
	if err := e.extend(ctx, &s, base, nil); err != nil || s.Stop != "publisher_total_changed" || len(stub.queries) != 5 {
		t.Fatalf("total %v %+v", err, s)
	}
}
