package main

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

const sampleDate = "2025-01-03"

func freshFixture(t *testing.T) (*session, report, []byte, receipt, []byte) {
	t.Helper()
	pkg := `{"id":"` + did + `","name":"synthetic","title":"Synthetic table","resources":[{"id":"` + rid + `","package_id":"` + did + `","state":"active","datastore_active":true,"token_required":"No"}]}`
	raw := []byte(`{"success":true,"result":{"count":1,"results":[` + pkg + `]}}`)
	body := []byte(`{"success":true,"result":{"resource_id":"` + rid + `","total":2,"limit":5,"offset":0,"fields":[{"id":"_id","type":"int"},{"id":"v","type":"text"}],"records":[{"_id":31,"v":"cell-content"},{"_id":33,"v":"0"}]}}`)
	r := receipt{URL: base + "/api/3/action/datastore_search?limit=5&offset=0&resource_id=" + rid + "&sort=_id+asc", At: "2025-01-03T11:00:00Z", Status: 200, Complete: true, Bytes: len(body), SHA: digest(body)}
	dir := t.TempDir()
	writeFresh(t, dir, r, body)
	_, _, a := fieldFixture()
	rows := []observation{{ID: other, Level: "review"}, {ID: did, Selected: rid, Level: "row_keys", Attempts: []attempt{a}}}
	return &session{dir: dir}, report{Catalog: digest(raw), Replay: digest([]byte("previous")), Rows: rows}, raw, r, body
}

func writeFresh(t *testing.T, dir string, r receipt, b []byte) {
	t.Helper()
	name := filepath.Join(dir, "fields-"+rid)
	if err := os.WriteFile(name+".json", encode(r), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name+".bin", b, 0600); err != nil {
		t.Fatal(err)
	}
}

// The installation branch must consume the cached pair without a request.
func cachedOnly(t *testing.T) *http.Client {
	return &http.Client{Transport: trip(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected request")
		return nil, nil
	})}
}

func TestFreshCapture(t *testing.T) {
	s, out, raw, r, _ := freshFixture(t)
	store := filepath.Join(s.dir, "store")
	if _, err := s.refreshFields(raw, out, s.dir, sampleDate); err == nil {
		t.Fatal("missing capture accepted")
	}
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Fatal("offline installation")
	}
	s.client = cachedOnly(t)
	got, err := s.refreshFields(raw, out, s.dir, sampleDate)
	if err != nil || got.Requested != 1 || got.Profiled != 1 || len(got.Items) != 1 || got.NonemptyCells != 2 || len(got.Issues) != 1 || got.Issues[0].Problem != "total_mismatch" || len(got.FlaggedIDs) != 1 || got.FlaggedIDs[0] != did {
		t.Fatal("invalid audit", err)
	}
	item := got.Items[0]
	query := portaljoin.ProfileRequest{CaptureIDs: []string{item.CaptureID}}
	before, err := portaljoin.Profile(t.Context(), store, query)
	if err != nil || before.FieldProfile != nil {
		t.Fatal("unexpected automatic profile", err)
	}
	query.IncludeFieldProfile = true
	after, err := portaljoin.Profile(t.Context(), store, query)
	if err != nil || !bytes.Equal(encode(after.FieldProfile), encode(item.Profile)) || before.ResultSHA256 == after.ResultSHA256 {
		t.Fatal("field audit differs from profile_portal", err)
	}
	if item.KeyCheck != "match" || item.TotalCheck != "mismatch" || item.SampleRequestedAt != r.At || item.SampleSHA256 != r.SHA || bytes.Contains(encode(got), []byte("cell-content")) {
		t.Fatal("invalid projection")
	}
	p, err := portals.Replay(t.Context(), store, portals.Lookup{ID: item.CaptureID})
	if err != nil || len(p.Sources) != 2 || p.Sources[0].Extract == nil || p.Sources[0].SHA256 != digest(raw) || p.Sources[0].Bytes != len(raw) || p.Sources[0].AccessDate != sampleDate || p.Sources[1].SHA256 != r.SHA || p.Sources[1].URL != r.URL {
		t.Fatal("invalid capture", err)
	}
	s.client = nil
	again, err := s.refreshFields(raw, out, s.dir, sampleDate)
	if err != nil || !bytes.Equal(encode(got), encode(again)) {
		t.Fatal("changed replay", err)
	}
	path := filepath.Join(store, "portal-pages", item.CaptureID+".json")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.refreshFields(raw, out, s.dir, sampleDate); err == nil {
		t.Fatal("corrupt capture accepted")
	}
}

func TestFreshRejectSubstitution(t *testing.T) {
	s, out, raw, r, b := freshFixture(t)
	s.client = cachedOnly(t)
	refuse := func(label string, raw []byte, out report) {
		t.Helper()
		if _, err := s.refreshFields(raw, out, s.dir, sampleDate); err == nil {
			t.Fatal("accepted", label)
		}
	}
	refuse("catalogue digest", append(raw, ' '), out)
	restricted := []byte(strings.Replace(string(raw), `"No"`, `"Yes"`, 1))
	changed := out
	changed.Catalog = digest(restricted)
	refuse("restricted resource", restricted, changed)
	writeFresh(t, s.dir, r, append(b, ' '))
	refuse("modified body", raw, out)
	r.URL += "&other=1"
	writeFresh(t, s.dir, r, b)
	refuse("modified URL", raw, out)
	if _, err := os.Stat(filepath.Join(s.dir, "store")); !os.IsNotExist(err) {
		t.Fatal("unexpected capture")
	}
}

func TestFreshInvalidPage(t *testing.T) {
	s, out, raw, r, _ := freshFixture(t)
	s.client = cachedOnly(t)
	body := []byte("<html>error</html>")
	r.Bytes, r.SHA = len(body), digest(body)
	writeFresh(t, s.dir, r, body)
	got, err := s.refreshFields(raw, out, s.dir, sampleDate)
	if err != nil || got.Requested != 1 || got.Profiled != 0 || len(got.Issues) != 1 || got.Issues[0].Problem != "field_page_schema_changed" {
		t.Fatal("malformed page counted", err)
	}
}
