package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

func fieldFixture() (portals.Result, resources.Sample, attempt) {
	s := resources.Sample{DatasetID: did, ResourceID: rid, CaptureID: digest([]byte("fixture")), Status: "sample_checked", AccessDate: "2025-01-02", Rows: 2, More: true, PublisherListsResource: true}
	total := 5
	p := portals.Result{
		CaptureID: s.CaptureID, Portal: "barcelona", Mode: "ckan_datastore", Total: &total, More: true,
		Request:  portals.Request{Portal: "barcelona", DatasetID: did, ResourceID: rid, Limit: 2},
		Datasets: []portals.Dataset{{ID: did, Resources: []portals.Resource{{ID: rid, Mode: "ckan_datastore"}}, Fields: []portals.Field{{Name: "_id", Type: "int"}, {Name: "v", Type: "numeric"}}}},
		Sources:  []portals.Source{{AccessDate: s.AccessDate}, {AccessDate: s.AccessDate}},
		Rows:     []map[string]any{{"_id": json.Number("31"), "v": "0"}, {"_id": json.Number("33"), "v": "private-cell"}},
	}
	a := attempt{ID: rid, Via: "datastore", Level: "row_keys", Observed: 2, keyIDs: []int{31, 33}, keyTotal: total,
		Receipts: []receipt{{At: "2025-01-03T10:01:02Z", URL: dataURL(rid), SHA: digest([]byte("key response")), Complete: true}}}
	return p, s, a
}

func TestFieldMatching(t *testing.T) {
	p, s, a := fieldFixture()
	x, why := matchFields(p, s, []attempt{a})
	if why != "" || x.SampleAccessDate != "2025-01-02" || x.KeyRequestedAt != a.Receipts[0].At || x.KeyCheck != "match" || x.TotalCheck != "match" || x.Profile.FieldCount != 1 || x.Profile.DeclaredTypes["numeric"] != 1 || x.Profile.Types["string"] != 2 {
		t.Fatal("unexpected comparison", why)
	}
	for _, s := range []string{"private-cell", "keyIDs", a.Receipts[0].URL} {
		if strings.Contains(string(encode(x)), s) {
			t.Fatal("value disclosed")
		}
	}
	a.keyIDs[1]++
	a.keyTotal++
	x, why = matchFields(p, s, []attempt{a})
	if why != "" || x.KeyCheck != "mismatch" || x.TotalCheck != "mismatch" || x.Profile.Rows != 2 {
		t.Fatal("lost differences")
	}
	a.keyTotal = -1
	x, why = matchFields(p, s, []attempt{a})
	if why != "" || x.KeyTotal != nil || x.TotalCheck != "unknown" {
		t.Fatal("estimated total compared")
	}
}

func TestFieldIdentity(t *testing.T) {
	for name, change := range map[string]func(*portals.Result){
		"portal":        func(p *portals.Result) { p.Portal = "other" },
		"dataset":       func(p *portals.Result) { p.Datasets[0].ID = other },
		"resource":      func(p *portals.Result) { p.Datasets[0].Resources[0].ID = other },
		"source":        func(p *portals.Result) { p.Sources = nil },
		"date":          func(p *portals.Result) { p.Sources[1].AccessDate = "2025-01-03" },
		"page":          func(p *portals.Result) { p.Request.Offset = 1 },
		"columns":       func(p *portals.Result) { p.Request.Columns = []string{"_id"} },
		"rows":          func(p *portals.Result) { p.Rows = p.Rows[:1] },
		"duplicate key": func(p *portals.Result) { p.Rows[1]["_id"] = p.Rows[0]["_id"] },
		"missing key":   func(p *portals.Result) { delete(p.Rows[1], "_id") },
	} {
		t.Run(name, func(t *testing.T) {
			p, s, a := fieldFixture()
			change(&p)
			if _, why := matchFields(p, s, []attempt{a}); why == "" {
				t.Fatal("mismatch accepted")
			}
		})
	}
}

func TestFieldKeyIDs(t *testing.T) {
	keys, total := fieldKeyIDs([]byte(`{"result":{"records":[{"_id":1},{"_id":9}],"total":40}}`))
	if len(keys) != 2 || keys[0] != 1 || keys[1] != 9 || total != 40 {
		t.Fatal("key page")
	}
	keys, total = fieldKeyIDs([]byte(`{"result":{"records":[{"_id":1}],"total_was_estimated":true,"total":1}}`))
	if len(keys) != 1 || total != -1 {
		t.Fatal("estimated total")
	}
}

func TestFieldMissingCapture(t *testing.T) {
	_, s, a := fieldFixture()
	r := resources.ReplayReport{Version: "resource-replay/v1", Rows: []resources.Sample{s}}
	r.Digest = digest(encode(r))
	old := encode(r)
	out := report{Replay: digest(old), Rows: []observation{{ID: did, Prior: s.Status, Original: rid, Selected: rid, Level: "row_keys", Attempts: []attempt{a}}}}
	dir := t.TempDir()
	got, err := fieldAudit(dir, out, old)
	if err != nil || got.Requested != 1 || got.Profiled != 0 || len(got.FlaggedIDs) != 1 || got.FlaggedIDs[0] != did || len(got.Issues) != 1 || got.Issues[0].Problem != "capture_not_found" {
		t.Fatal("missing capture not accounted for", err)
	}
	out.Rows[0].Selected = other
	got, err = fieldAudit(dir, out, old)
	if err != nil || len(got.Issues) != 1 || got.Issues[0].Problem != "unmatched_sample" {
		t.Fatal("resource substitution accepted")
	}
	r.Rows[0].Rows++
	if _, err = fieldAudit(dir, out, encode(r)); err == nil {
		t.Fatal("modified file accepted")
	}
	out.Replay = digest(encode(r))
	if _, err = fieldAudit(dir, out, encode(r)); err == nil {
		t.Fatal("modified replay accepted")
	}
}
