package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const did = "11111111-1111-1111-1111-111111111111"
const rid = "22222222-2222-2222-2222-222222222222"
const other = "33333333-3333-3333-3333-333333333333"
const static = "https://opendata-ajuntament.barcelona.cat/resources/bcn/example.csv"

func example(id string) resource {
	return resource{ID: id, Package: did, URL: base + "/dataset/" + did + "/resource/" + id + "/download", State: "active", Format: "CSV", Name: "example.csv"}
}
func encode(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func fixture(rs ...resource) (catalog, replay) {
	c := catalog{Success: true}
	c.Result.Count = 1
	c.Result.Results = []dataset{{ID: did, Name: "test", Resources: rs}}
	return c, replay{Version: "resource-replay/v1", Rows: []previous{{ID: did, Status: "no_capture"}}}
}

type trip func(req *http.Request) (*http.Response, error)

func (f trip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func TestPrefixReplay(t *testing.T) {
	c, p := fixture(example(rid))
	s := session{dir: t.TempDir()}
	s.client = &http.Client{Transport: trip(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != example(rid).URL || req.Header.Get("Range") != "bytes=0-131071" || req.Header.Get("Authorization") != "" {
			t.Fatal(req)
		}
		return response(200, "a,b\n1,2\n"+strings.Repeat("x", prefix)), nil
	})}
	live, e := s.run(encode(c), encode(p))
	if e != nil || live.Missing["rows"] != 1 {
		t.Fatal(live, e)
	}
	a := live.Rows[0].Attempts[0]
	if a.Observed != 1 || a.Receipts[0].Bytes != prefix || a.Receipts[0].Complete {
		t.Fatal(a)
	}
	s.client = nil
	again, e := s.run(encode(c), encode(p))
	if e != nil || !reflect.DeepEqual(live, again) {
		t.Fatal(e)
	}
	f := filepath.Join(s.dir, "file-"+rid+".bin")
	if e = os.WriteFile(f, make([]byte, prefix), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.run(encode(c), encode(p)); !errors.Is(e, invalid) {
		t.Fatal("tampering accepted", e)
	}
}
func TestSamePublisherRedirect(t *testing.T) {
	r := example(rid)
	if staticFile(r, static) != static {
		t.Fatal("named alias refused")
	}
	for _, bad := range []string{"http" + static[5:], static + "?x", static + "#x", strings.Replace(static, "bcn/", "bcn/../", 1), strings.Replace(static, "bcn/", "other/", 1), strings.Replace(static, "example.csv", "example2.csv", 1), strings.Replace(static, "https://", "https://guest@", 1), strings.Replace(static, ".cat/", ".cat.example.org/", 1), strings.Replace(static, ".cat/", ".cat:443/", 1), strings.Replace(static, "/bcn/", "/bcn%2f", 1)} {
		if staticFile(r, bad) != "" {
			t.Error(bad)
		}
	}
	r.Token = "Yes"
	if staticFile(r, static) != "" {
		t.Fatal("accepted protected file")
	}
	r.Token = "No"
	s := session{dir: t.TempDir()}
	s.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: trip(func(q *http.Request) (*http.Response, error) {
		res := response(302, "untrusted")
		res.Header.Set("Location", static)
		return res, nil
	})}
	rec, _, err := s.get("first", r.URL, prefix, r)
	if err != nil || rec.Alias != static || rec.SHA != "" {
		t.Fatal(rec, err)
	}
	s.next = time.Time{}
	rec, _, err = s.get("second", static, prefix, resource{})
	if err != nil || rec.Alias != "" || rec.Problem != "redirect_blocked" {
		t.Fatal(rec, err)
	}
}
func TestAlternatives(t *testing.T) {
	first, second, protected := example(rid), example(other), example("44444444-4444-4444-4444-444444444444")
	protected.Token = "Yes"
	protected.Active = true
	c, p := fixture(second, protected, first)
	s := session{dir: t.TempDir()}
	s.client = &http.Client{Transport: trip(func(req *http.Request) (*http.Response, error) {
		s.next = time.Time{}
		switch req.URL.String() {
		case first.URL:
			return response(200, "<html>error</html>"), nil
		case second.URL:
			return response(200, "a,b\n0,1\n"), nil
		default:
			t.Fatal("unexpected access")
			return nil, invalid
		}
	})}
	got, e := s.run(encode(c), encode(p))
	if e != nil || got.Counts["rows"] != 1 || got.Rows[0].Restricted != 1 || got.Rows[0].Selected != other || len(got.Rows[0].Attempts) != 2 || s.calls != 2 {
		t.Fatal(got, e)
	}
	slices.Reverse(c.Result.Results[0].Resources)
	again, e := s.run(encode(c), encode(p))
	if e != nil || s.calls != 2 || !reflect.DeepEqual(again.Rows, got.Rows) {
		t.Fatal(again, e)
	}
	c, p = fixture(protected)
	restricted, e := s.run(encode(c), encode(p))
	if e != nil || restricted.Counts["restricted"] != 1 || s.calls != 2 {
		t.Fatal(restricted, e)
	}
}
func TestBlockedAliasTriesDifferentEdition(t *testing.T) {
	smallest, nearby, first := example(rid), example(other), example("44444444-4444-4444-4444-444444444444")
	smallest.Size, nearby.Size, first.Size = encode(10), encode(11), encode(30)
	for _, r := range []*resource{&smallest, &nearby, &first} {
		r.Format = "ZIP"
		r.Name = "layer.zip"
	}
	c, p := fixture(first, smallest, nearby)
	s := session{dir: t.TempDir()}
	s.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: trip(func(req *http.Request) (*http.Response, error) {
		s.next = time.Time{}
		if req.URL.String() == smallest.URL {
			res := response(302, "")
			res.Header.Set("Location", "https://unrelated.example.org/layer.zip")
			return res, nil
		}
		if req.URL.String() != first.URL {
			t.Fatal("unexpected fallback")
		}
		return response(404, ""), nil
	})}
	out, e := s.run(encode(c), encode(p))
	if e != nil || len(out.Rows[0].Attempts) != 2 || out.Rows[0].Attempts[1].ID != first.ID {
		t.Fatal(e, out)
	}
}

func TestDataStorePresence(t *testing.T) {
	const good = `{"success":true,"result":{"resource_id":"r","limit":2,"offset":0,"total":4,"fields":[{"id":"_id"}],"records":[{"_id":1},{"_id":3}]}}`
	if l, n, _ := dataStore([]byte(good), "r", true); l != "row_keys" || n != 2 {
		t.Fatal(l, n)
	}
	empty := strings.Replace(strings.Replace(good, `"total":4`, `"total":0`, 1), `[{"_id":1},{"_id":3}]`, "[]", 1)
	if l, n, _ := dataStore([]byte(empty), "r", true); l != "empty" || n != 0 {
		t.Fatal(l, n)
	}
	for _, pair := range [][2]string{{`"total":4`, `"total":0`}, {`"offset":0`, `"offset":null`}, {`"_id":3`, `"_id":1`}, {`"_id":3`, `"_id":3,"name":0`}, {`"r"`, `"s"`}, {`"success":true`, `"success":false,"success":true`}, {`"limit":2`, `"limit":5`}} {
		if l, _, _ := dataStore([]byte(strings.Replace(good, pair[0], pair[1], 1)), "r", true); l != "review" {
			t.Fatal(pair)
		}
	}
	if l, _, _ := dataStore([]byte(good), "r", false); l != "review" {
		t.Fatal("unbounded data")
	}
}
func TestInputPins(t *testing.T) {
	s := session{dir: t.TempDir(), client: &http.Client{}}
	if e := s.pin([]byte("catalog"), []byte("replay")); e != nil {
		t.Fatal(e)
	}
	s.client = nil
	if e := s.pin([]byte("catalog"), []byte("replay")); e != nil {
		t.Fatal(e)
	}
	if e := s.pin([]byte("catalog2"), []byte("replay")); e == nil {
		t.Fatal("mixed catalogues")
	}
	if e := s.pin([]byte("catalog"), []byte("replay2")); e == nil {
		t.Fatal("mixed cohorts")
	}
}
func TestRefusals(t *testing.T) {
	c, p := fixture(example(rid))
	s := session{dir: t.TempDir()}
	if _, e := s.run(encode(c), encode(p)); !errors.Is(e, missing) {
		t.Fatal(e)
	}
	for _, bad := range [][]byte{append(encode(c), []byte("{}")...), bytes.Replace(encode(c), []byte(`"Success":true`), []byte(`"success":false,"Success":true`), 1), bytes.ReplaceAll(encode(c), []byte(base), []byte("https://example.org")), bytes.ReplaceAll(encode(c), []byte(rid), []byte("../file"))} {
		if _, e := s.run(bad, encode(p)); !errors.Is(e, invalid) {
			t.Fatal(e)
		}
	}
	c, p = fixture(example(rid), example(rid))
	if _, e := inputs(c, p); e == nil {
		t.Fatal("repeat")
	}
	c, p = fixture(example(rid))
	p.Rows = append(p.Rows, p.Rows[0])
	if _, e := inputs(c, p); e == nil {
		t.Fatal("repeat")
	}
}
func TestRangeIntegrity(t *testing.T) {
	for _, x := range []struct {
		status       int
		rangeValue   string
		n            int
		complete, ok bool
	}{
		{200, "", 6, false, true}, {200, "", 5, true, true}, {200, "bytes 0-5/6", 6, false, true},
		{200, "bytes 0-4/5", 5, true, true}, {200, "bytes 0-5/6", 5, false, false}, {200, "bytes 1-4/5", 4, false, false},
		{206, "bytes 0-4/7", 5, false, true}, {206, "bytes 0-3/4", 4, true, true}, {206, "bytes 0-4/5", 5, true, true},
		{206, "bytes 0-3/5", 4, false, false}, {206, "bytes 0-4/9", 4, false, false}, {206, "bytes 1-4/5", 4, false, false}, {206, "bytes 0-4/4", 5, false, false}, {206, "", 5, false, false},
	} {
		if full, ok := whole(x.status, x.rangeValue, x.n, 5); ok != x.ok || full != x.complete {
			t.Fatal(x, full, ok)
		}
	}
}
func TestCooldown(t *testing.T) {
	now := time.Now()
	for _, h := range []string{"", "10", "65", now.Add(90 * time.Second).UTC().Format(http.TimeFormat)} {
		s := session{}
		s.backoff(h, now)
		if s.next.Before(now.Add(20*time.Second)) || s.limits != 1 || h == "65" && s.next.Sub(now) != 65*time.Second {
			t.Fatal(h, s)
		}
		s.backoff("1", now)
		s.client = &http.Client{Transport: trip(func(*http.Request) (*http.Response, error) {
			t.Fatal("network after cooldown")
			return nil, fmt.Errorf("blocked")
		})}
		if _, _, err := s.fetch("https://example.org", 10, resource{}); err == nil {
			t.Fatal("did not stop")
		}
	}
}
