package main

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCartographicRedirect(t *testing.T) {
	r := example(rid)
	r.Name = "layer.shp"
	r.Format = "SHP"
	s := session{}
	good := "https://w20.bcn.cat/CartoBCN/getFile.ashx?prod=123.BARCELONA.2"
	if s.alias(r, good) != "" {
		t.Fatal("unrequested redirect")
	}
	s.carto = true
	if s.alias(r, good) != good {
		t.Fatal("expected endpoint")
	}
	if s.alias(example(rid), good) != "" || s.alias(resource{}, good) != "" {
		t.Fatal("unbound relay")
	}
	for _, bad := range []string{"http" + good[5:], good + "&key=0", good + "#x", strings.Replace(good, "w20.", "w21.", 1), strings.Replace(good, "w20.", "user@w20.", 1), strings.Replace(good, ".cat/", ".cat.example/", 1), strings.Replace(good, "123.", "../", 1), strings.Replace(good, ".ashx", ".ashx/", 1)} {
		if s.alias(r, bad) != "" {
			t.Error("invalid product URL")
		}
	}
	r.Token = "Yes"
	if s.alias(r, good) != "" {
		t.Fatal("protected file")
	}
}

func TestSmallArchive(t *testing.T) {
	if _, err := exec.LookPath("bsdtar"); err != nil {
		t.Skip("requires bsdtar")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "example.csv")
	if err := os.WriteFile(input, []byte("a,b\n1,2\n3,4\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "example.7z")
	if err := exec.Command("bsdtar", "-cf", f, "--format=7zip", "-C", dir, "example.csv").Run(); err != nil {
		t.Fatal(err)
	}
	b, e := os.ReadFile(f)
	if e != nil {
		t.Fatal(e)
	}
	r := example(rid)
	r.Name = "example.7z"
	r.Format = "application/x-7z-compressed"
	s := session{dir: dir, client: &http.Client{Transport: trip(func(q *http.Request) (*http.Response, error) {
		if q.URL.String() != r.URL || q.Header.Get("Range") != "bytes=0-2097151" {
			t.Fatal("unexpected route")
		}
		return response(200, string(b)), nil
	})}}
	for _, tc := range []struct {
		name, level, reason string
		part                []byte
	}{
		{"example.7z", "rows", "7z_csv_records", b[:32]},
		{"different.7z", "structure", "7z_member_unverified", b[:32]},
		{"example.7z", "structure", "prefix_changed", bytes.Repeat([]byte{1}, 32)},
	} {
		a := attempt{Format: r.Format, Level: "structure"}
		r.Name = tc.name
		if err := s.checkSmall(&a, r, receipt{URL: r.URL}, tc.part); err != nil || a.Level != tc.level || a.Reason != tc.reason || a.Level == "rows" && a.Observed != 2 {
			t.Fatal(a, err)
		}
		s.client = nil
	}
	if n, e := sampleCSV(strings.NewReader("<html>error</html>")); e == nil || n != 0 {
		t.Fatal(n, e)
	}
}
func TestLimitedAndMalformedResponses(t *testing.T) {
	s := session{dir: t.TempDir(), client: &http.Client{Transport: trip(func(req *http.Request) (*http.Response, error) {
		res := response(429, "do not store me")
		res.Header.Set("Retry-After", "600")
		return res, nil
	})}}
	r, b, e := s.get("test", example(rid).URL, prefix, example(rid))
	if e != nil || len(b) != 0 || r.Problem != "cooldown" || r.SHA != "" {
		t.Fatal(r, e)
	}
	if _, _, e = s.get("different", example(other).URL, prefix, example(other)); e == nil {
		t.Fatal("did not stop after a long backoff")
	}
	s.client = nil
	if _, _, e = s.get("test", example(other).URL, prefix, example(other)); e == nil {
		t.Fatal("unrelated cache reused")
	}
}
