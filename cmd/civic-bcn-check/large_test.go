package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

func TestSpool(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "spool")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := &spool{f: f, body: strings.NewReader("abcdefghi"), size: 10}
	b := make([]byte, 2)
	for _, tc := range []struct {
		off, stored int64
		want        string
	}{{3, 5, "de"}, {0, 5, "ab"}, {4, 6, "ef"}} {
		if _, err = p.ReadAt(b, tc.off); err != nil || string(b) != tc.want || p.written != tc.stored {
			t.Fatal(err, p.written, string(b))
		}
	}
	for _, off := range []int64{-1, 9, 10, 1 << 62} {
		if _, err = p.ReadAt(b, off); err == nil || p.written != 6 {
			t.Fatal("out of range", off)
		}
	}
	if _, err = p.ReadAt(b, 8); err == nil || p.written != 9 {
		t.Fatal("short read")
	}
	if _, err = p.ReadAt(b, 0); err == nil {
		t.Fatal("continued after failure")
	}
}

func TestLargePackageReceipts(t *testing.T) {
	const size = 3 << 20
	first := receipt{URL: example(rid).URL, SHA: digest([]byte("abcd")), Bytes: 4}
	for _, tc := range []struct {
		status  int
		data    string
		length  int64
		cr, why string
	}{
		{200, "abcd" + strings.Repeat("x", 508), size, fullRange(size), "invalid_sqlite_header"},
		{200, "xxxxxx", size, "", "prefix_changed"},
		{200, "abc", size, "", "read"},
		{200, "abcdef", size - 1, "", "invalid_response"},
		{200, "abcdef", size, "bytes 5-7/8", "invalid_response"},
		{200, "abcdef", -1, "", "invalid_response"},
		{206, "abcdef", size, "", "invalid_response"},
		{302, "", 0, "", "redirect_blocked"},
		{429, "", 0, "", "cooldown"},
		{403, "", 0, "", "http"},
	} {
		s := session{dir: t.TempDir(), client: &http.Client{Transport: trip(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Range") != "" || req.URL.String() != first.URL {
				t.Fatal(req)
			}
			r := response(tc.status, tc.data)
			r.Header.Set("Content-Range", tc.cr)
			r.ContentLength = tc.length
			return r, nil
		})}}
		// Only the four-byte prefix is consumed for a changed revision.
		a, err := s.largeSample(first, rid, size)
		if err != nil || a.Reason != tc.why || a.Observed != 0 || s.calls != 1 {
			t.Fatal(a, err)
		}
		s.client = nil
		b, err := s.largeSample(first, rid, size)
		if err != nil || !bytes.Equal(encode(a), encode(b)) {
			t.Fatal(b, err)
		}
		if a.Reason == "prefix_changed" {
			if s.packageBytes != 4 {
				t.Fatal(s.packageBytes)
			}
			if err = os.WriteFile(filepath.Join(s.dir, "package-"+rid+".bin"), []byte("fake"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = s.largeSample(first, rid, size); !errors.Is(err, invalid) {
				t.Fatal("accepted altered bytes")
			}
		}
	}
	for _, s := range []*session{{packageCalls: 12}, {packageBytes: maxPackageBytes - size + 1}} {
		s.client = &http.Client{Transport: trip(func(*http.Request) (*http.Response, error) { t.Fatal("network after cap"); return nil, io.EOF })}
		if _, err := s.streamPackage("", first, size); err == nil {
			t.Fatal("limit ignored")
		}
	}
}

func TestSpatialSampleExport(t *testing.T) {
	s, c, p := serviceFixture(t, "WMSVIALITAT", blockedLink(), response(200, serviceWMS), servicePNG(t, 512, false))
	raw := encode(c)
	report, err := s.run(raw, encode(p))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "samples")
	if s.exportSamples(report, raw, dir) == nil {
		t.Fatal("exported online")
	}
	s.client = nil
	if err = s.exportSamples(report, raw, dir); err != nil {
		t.Fatal(err)
	}
	if s.exportSamples(report, raw, dir) == nil {
		t.Fatal("overwrote prior export")
	}
	install := func() error {
		_, e := resources.Install(t.Context(), t.TempDir(), filepath.Join(dir, "manifest.json"), dir, "")
		return e
	}
	if err = install(); err != nil {
		t.Fatal(err)
	}
	rec := report.Rows[0].Attempts[1].Receipts[1]
	if err = os.WriteFile(filepath.Join(dir, rec.SHA), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if install() == nil {
		t.Fatal("installed damaged export")
	}
}
