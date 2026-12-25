package acquire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func checkCode(t *testing.T, err error, want string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
}

func TestRefreshAndReplay(t *testing.T) {
	root := t.TempDir()
	const initial = "id;when;lat;lon\n001;2025-04-04;41;2\n"
	body := initial
	pin := snapshot.Pin{File: "sensors.csv", URL: "https://example.org/sensors.csv", SHA256: snapshot.Hash([]byte(initial))}
	source := packs.Source{Key: "sensors", DatasetID: "pack:other:sensors", AccessDate: "2025-04-06", Publisher: "Example", Input: pin, Profile: &snapshot.Profile{City: "other", Title: "Test sensors", Delimiter: ";", Columns: []string{"id", "when", "lat", "lon"}, KeyColumns: []string{"id"}, Date: "when", Latitude: "lat", Longitude: "lon"}}
	raw, _ := json.Marshal(packs.Pack{Version: "civic-pack/v1", City: "other", Timezone: "Europe/London", Sources: []packs.Source{source}})
	path := filepath.Join(t.TempDir(), "example.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := packs.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a := New(p)
	calls := 0
	a.fetch = func(_ context.Context, u string, w io.Writer, _ int64) (string, error) {
		calls++
		if u != pin.URL {
			t.Fatal("unreviewed URL")
		}
		_, err := io.WriteString(w, body)
		return u, err
	}
	req := Request{Key: source.Key}
	_, err = a.Prepare(t.Context(), root, Request{Key: "../other"})
	checkCode(t, err, "unknown_source")
	if calls != 0 {
		t.Fatal("fetched unknown key")
	}
	body += "2;2025-04-05;42;3\n"
	_, err = a.Prepare(t.Context(), root, req)
	checkCode(t, err, "digest_mismatch")
	body = initial
	first, err := a.Prepare(t.Context(), root, req)
	if err != nil || !first.Pinned || first.Status != "installed" || first.Rows != 1 {
		t.Fatal(first, err)
	}
	got, err := a.Prepare(t.Context(), root, req)
	if err != nil || got.Status != "cached" || got.Fetched || calls != 2 || got.ID != first.ID {
		t.Fatal(got, err)
	}
	req.Refresh = true
	for _, bad := range []string{"id;bad;lon\n1;2;3\n", initial + "2;2025-04-31;40;2\n", initial + "2;2025-04-05;NaN;2\n", initial + ";2025-04-01;41;2\n"} {
		body = bad
		_, err = a.Prepare(t.Context(), root, req)
		checkCode(t, err, "schema_changed")
	}
	body = initial + "2;2025-04-05;42;3\n"
	revised, err := a.Prepare(t.Context(), root, req)
	if err != nil || revised.Pinned || revised.Status != "revised" || revised.ID == first.ID || revised.PinnedID != first.ID || revised.Rows != 2 {
		t.Fatal(revised, err)
	}
	same, err := a.Prepare(t.Context(), root, req)
	if err != nil || same.ID != revised.ID || same.Status != "unchanged" {
		t.Fatal(same, err)
	}
	results, err := a.Discover(root, Search{Query: "sensors"})
	if err != nil || results.Total != 1 || results.Matches[0].Revisions != 2 || results.Matches[0].PinID != first.ID {
		t.Fatal(results, err)
	}
	m, idx, raw, err := snapshot.LoadSource(root, first.ID)
	if err != nil || string(raw) != initial {
		t.Fatal(err)
	}
	if _, err := tabular.Visit(m, idx, raw, nil); err != nil {
		t.Fatal(err)
	}
	file, _ := snapshot.Filenames(m)
	name := filepath.Join(root, first.ID, file)
	if err = os.Chmod(name, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(name, []byte(body[:len(initial)-2]+"3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	req.Refresh = false
	_, err = a.Prepare(t.Context(), root, req)
	checkCode(t, err, "digest_mismatch")
}

func TestDiscoverAndPortal(t *testing.T) {
	p, err := packs.Load("")
	if err != nil {
		t.Fatal(err)
	}
	a := New(p)
	root := t.TempDir()
	q := Search{Query: "bicing", Month: "2025-04", Limit: 1}
	first, err := a.Discover(root, q)
	if err != nil || first.Total != 2 || first.Next == "" {
		t.Fatal(first, err)
	}
	q.Cursor = first.Next
	second, err := a.Discover(root, q)
	if err != nil || first.Matches[0].Key == second.Matches[0].Key || second.Next != "" {
		t.Fatal(second, err)
	}
	q.Month = "2024-04"
	_, err = a.Discover(root, q)
	checkCode(t, err, "invalid_request")
	s, _ := p.Find("bicing-status-2025-04")
	u, _ := url.Parse(s.Input.URL)
	a.fetch = func(_ context.Context, raw string, w io.Writer, _ int64) (string, error) {
		req, err := url.Parse(raw)
		if err != nil || req.Query().Get("q") != "bicing&rows=100" || req.Query().Get("rows") != "5" {
			t.Fatal(raw)
		}
		_, err = io.WriteString(w, `{"success":true,"result":{"count":1,"results":[{"id":"`+s.DatasetID+`","name":"status","resources":[{"id":"`+filepath.Base(filepath.Dir(u.Path))+`","url":"https://untrusted.invalid"},{"id":"unknown"}]}]}}`)
		return raw, err
	}
	portal, err := a.Portal(t.Context(), root, PortalRequest{Query: "bicing&rows=100"})
	if err != nil || len(portal.Matches) != 1 || len(portal.Matches[0].SourceKeys) != 1 || portal.Matches[0].SourceKeys[0] != s.Key {
		t.Fatal(portal, err)
	}
}
func TestPinnedRedirectPolicy(t *testing.T) {
	request := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	src := request("https://example.org/a")
	allowed := request("https://example.org/b")
	if err := client.CheckRedirect(allowed, []*http.Request{src, src, src}); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{"http://example.org/b", "https://example.com/b", "https://user@example.org/b", "https://example.org/b?token=blocked"} {
		if client.CheckRedirect(request(dest), []*http.Request{src}) != http.ErrUseLastResponse {
			t.Fatal(dest)
		}
	}
	if client.CheckRedirect(allowed, []*http.Request{src, src, src, src}) != http.ErrUseLastResponse {
		t.Fatal("too many redirects")
	}
}

// Check all reviewed sources against the exact historical bytes, without HTTP.
func TestBarcelonaPins(t *testing.T) {
	root := os.Getenv("CIVIC_PACK_STORE")
	if root == "" {
		t.Skip("set CIVIC_PACK_STORE to the audited store including the three place directories")
	}
	p, err := packs.Load("")
	if err != nil {
		t.Fatal(err)
	}
	a := New(p)
	a.fetch = func(context.Context, string, io.Writer, int64) (string, error) {
		return "", errors.New("unexpected network")
	}
	for _, s := range p.Sources {
		result, err := a.Prepare(t.Context(), root, Request{Key: s.Key})
		if err != nil || result.Status != "cached" || !result.Pinned {
			t.Errorf("%s: %v %s", s.Key, err, result.Status)
		}
	}
}

func TestRepeatedIdenticalPublication(t *testing.T) {
	p, err := packs.Load("../../examples/xema-points.json")
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(`[{"codi_estacio":"A","nom_estacio":"Test","latitud":41.4,"longitud":2,"nom_municipi":"Barcelona"}]`)
	p.Sources[0].Input.SHA256 = snapshot.Hash(raw)
	s := p.Sources[0]
	root, dir := t.TempDir(), t.TempDir()
	input := filepath.Join(dir, s.Input.File)
	if err = os.WriteFile(input, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, date := range []string{"2025-03-01", "2025-03-02"} {
		pins, _ := json.Marshal(map[string]any{"access_date": date, "inputs": []snapshot.Pin{s.Input}})
		path := filepath.Join(dir, "pins.json")
		if err = os.WriteFile(path, pins, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = snapshot.Import(root, path, input, "", s.Adapter()); err != nil {
			t.Fatal(err)
		}
	}
	a := New(p)
	a.fetch = func(_ context.Context, u string, w io.Writer, _ int64) (string, error) {
		_, err := w.Write(raw)
		return u, err
	}
	inventory, err := a.Discover(root, Search{})
	if err != nil || inventory.Matches[0].Revisions != 2 {
		t.Fatal(err, inventory)
	}
	for _, refresh := range []bool{false, true} {
		result, err := a.Prepare(t.Context(), root, Request{Key: s.Key, Refresh: refresh})
		if err != nil || result.PinnedID != inventory.Matches[0].PinID || result.ID != result.PinnedID {
			t.Fatal(err, result)
		}
	}
}

func TestRegionalLibrary(t *testing.T) {
	lib, err := packs.Library("")
	if err != nil {
		t.Fatal(err)
	}
	a := New(lib[0])
	a.Other = lib[1:]
	root := t.TempDir()
	called := false
	a.fetch = func(_ context.Context, u string, _ io.Writer, _ int64) (string, error) {
		called = true
		if !strings.Contains(u, "/resource/kvmv-ahh4.json?") || !strings.Contains(u, "17079") {
			t.Fatal(u)
		}
		return "", errors.New("mock offline")
	}
	_, err = a.Prepare(t.Context(), root, Request{Key: "girona-schools-2024"})
	if !called || err == nil {
		t.Fatal("failed to dispatch to city pack")
	}
	_, err = a.Discover(root, Search{City: "unknown"})
	checkCode(t, err, "unknown_city")
	inv, err := a.Discover(root, Search{City: "Mataró", Month: "2025-04"})
	if err != nil || inv.Total != 2 || inv.Matches[0].Key != "mataro-air-2025-04" || inv.Matches[1].Key != "mataro-power-2025-04" {
		t.Fatal(inv, err)
	}
	inv, err = a.Discover(root, Search{City: "Terrassa", Limit: 1})
	if err != nil || inv.Next == "" {
		t.Fatal(inv, err)
	}
	_, err = a.Discover(root, Search{City: "Girona", Limit: 1, Cursor: inv.Next})
	checkCode(t, err, "invalid_request")
	isolated := New(lib[1])
	_, err = isolated.Prepare(t.Context(), root, Request{Key: "girona-schools-2024"})
	checkCode(t, err, "unknown_source")
}

func TestCataloniaPins(t *testing.T) {
	store := os.Getenv("CIVIC_CATALONIA_STORE")
	if store == "" {
		t.Skip("set CIVIC_CATALONIA_STORE to the reviewed municipal captures")
	}
	lib, err := packs.Library("")
	if err != nil {
		t.Fatal(err)
	}
	engine := New(lib[0])
	engine.Other = lib[1:]
	engine.fetch = func(context.Context, string, io.Writer, int64) (string, error) {
		return "", errors.New("unexpected download")
	}
	count := 0
	for _, p := range engine.Other {
		for _, s := range p.Sources {
			v, err := engine.Prepare(t.Context(), store, Request{Key: s.Key})
			if err != nil || !v.Pinned || v.Fetched || v.Status != "cached" || v.DatasetID != s.DatasetID {
				t.Fatalf("%s: %v %v", s.Key, v, err)
			}
			count++
		}
	}
	if count != 78 {
		t.Fatal(count)
	}
}
