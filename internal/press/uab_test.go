package press

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestUABPreview(t *testing.T) {
	tool := UABTool()
	got, err := tool.Run("", []byte(`{"series":["excursionista","teareg"],"dry_run":true}`))
	if err != nil {
		t.Fatal(err)
	}
	out := got.(uabResults)
	if !out.DryRun || len(out.Rows) > 0 || len(out.Manifests) != 2 || out.Manifests[0].URL != "https://ddd.uab.cat/pub/excursionista/excursionista.sha256" || out.Manifests[1].RecordURL != "https://ddd.uab.cat/record/68116" || out.Manifests[1].SHA256 != "" {
		t.Fatal(out)
	}
	for _, q := range []string{
		`{}`, `{"series":null}`, `{"series":[]}`, `{"series":["mirador"]}`, `{"series":["teareg","teareg"]}`,
		`{"series":["teareg"],"offset":-1}`, `{"series":["teareg"],"limit":0}`, `{"series":["teareg"],"limit":21}`,
		`{"series":["teareg"],"from":"1896-02-31"}`, `{"series":["teareg"],"from":"1896-03-01","until":"1896-02-28"}`,
	} {
		if q == "{}" {
			q = `{"dry_run":true}`
		} else {
			q = strings.TrimSuffix(q, "}") + `,"dry_run":true}`
		}
		if _, err := tool.Run("", []byte(q)); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
}

func TestUABIssueBinding(t *testing.T) {
	digest := snapshot.Hash([]byte("PDF"))
	good := "teareg_a1896m7d11n231.pdf"
	issue, ok := parseUABIssue(good, digest)
	if !ok || issue.IssueDate != "1896-07-11" || issue.Newspaper != "Lo Teatro Regional" || issue.Edition != "231" || issue.SHA256 != digest || issue.File != good || issue.SourceURL != "https://ddd.uab.cat/pub/teareg/"+good || issue.RecordURL != "https://ddd.uab.cat/record/68116" {
		t.Fatal(issue)
	}
	if _, ok := parseUABIssue(good, digest[:63]); ok {
		t.Fatal("short digest")
	}
	for _, file := range []string{
		"../" + good, good + "?file", good + "\n", strings.ToUpper(good), "teareg_a1896m7d11n231@bnc.pdf",
		"teareg_a1896m7d11v1n231.pdf", "teareg_a1896m7n231.pdf", "teareg_a1896m13d1n1.pdf", "teareg_a2026m1d1n1.pdf",
		"borinot_a1927m6d2v4n184.pdf", "excursionista_a1882m6d31y5n44@bnc.pdf",
		"excursionista_a1883m2d31y6n52@bnc.pdf", "excursionista_a1883m7d31y6n57.pdf",
	} {
		if _, ok := parseUABIssue(file, digest); ok {
			t.Error(file)
		}
	}
}

func TestUABManifestPagination(t *testing.T) {
	digest := snapshot.Hash([]byte("test input"))
	row := func(name string) string { return digest + "  " + name + ".pdf\r\n" }
	a := row("teareg_a1896m7d11n231")
	b := row("teareg_a1896m7d18n232")
	c := row("borinot_a1927m6d2v5n184")
	extra := row("teareg_a1897m10d1nSUPL")
	for _, bad := range []string{"", "<html>", a + a, a + c, a + row("teareg_a/../abc"), a[1:], a + strings.Replace(b, digest, "bad", 1), extra, strings.Repeat("x", uabManifestLimit+1)} {
		if _, _, err := parseUABManifest("teareg", []byte(bad)); err == nil {
			t.Errorf("accepted invalid manifest of %d bytes", len(bad))
		}
	}
	calls := 0
	read := func(_ context.Context, url string, n int64) ([]byte, error) {
		calls++
		if n != 128<<10 {
			t.Fatal(n)
		}
		switch url {
		case "https://ddd.uab.cat/pub/teareg/teareg.sha256":
			return []byte(b + extra + a), nil
		case "https://ddd.uab.cat/pub/borinot/borinot.sha256":
			return []byte(c), nil
		}
		t.Fatal(url)
		return nil, nil
	}
	q := uabRequest{Series: []string{"borinot", "teareg"}, Limit: 2}
	out, err := searchUAB(t.Context(), q, read)
	if err != nil || calls != 2 || out.Total != 3 || out.Skipped != 1 || out.Manifests[1].Skipped != 1 || out.Manifests[1].SHA256 != snapshot.Hash([]byte(b+extra+a)) || !day(out.Manifests[0].AccessDate) || out.Next == nil || *out.Next != 2 || len(out.Rows) != 2 || out.Rows[0].Edition != "231" || out.Rows[1].Edition != "232" {
		t.Fatal(out, err)
	}
	q.Offset = *out.Next
	out, err = searchUAB(t.Context(), q, read)
	if err != nil || out.Next != nil || len(out.Rows) != 1 || out.Rows[0].Edition != "184" {
		t.Fatal(out, err)
	}
	q.From, q.Until, q.Offset = "1896-07-18", "1896-07-18", 0
	out, err = searchUAB(t.Context(), q, read)
	if err != nil || out.Total != 1 || out.Rows[0].Edition != "232" {
		t.Fatal(out, err)
	}
	before := calls
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := searchUAB(ctx, q, read); !errors.Is(err, context.Canceled) || calls != before {
		t.Fatal(err)
	}
	if _, err := readUAB(ctx, "", 32); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestUABRealManifests(t *testing.T) {
	dir := os.Getenv("CIVIC_UAB_FIXTURES")
	if dir == "" {
		t.Skip("set CIVIC_UAB_FIXTURES to the reviewed UAB directory")
	}
	load := func(file string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	verified := 0
	for _, test := range []struct {
		series, record    string
		accepted, skipped int
	}{
		{"teareg", "teareg-record.html", 308, 2}, {"borinot", "borinot-record.html", 182, 0}, {"excursionista", "excur-record.html", 121, 5},
	} {
		issues, skip, err := parseUABManifest(test.series, load(test.series+".sha256"))
		if err != nil || len(issues) != test.accepted || skip != test.skipped {
			t.Fatal(test, len(issues), skip, err)
		}
		record := load(test.record)
		if !bytes.Contains(record, []byte("creativecommons.org/publicdomain/mark/1.0/")) {
			t.Fatal("review the rights statement")
		}
		for _, issue := range issues {
			if !bytes.Contains(record, []byte(`href="`+issue.SourceURL+`"`)) {
				t.Fatal(issue.SourceURL)
			}
			if _, err := os.Stat(filepath.Join(dir, issue.File)); os.IsNotExist(err) {
				continue
			}
			if snapshot.Hash(load(issue.File)) != issue.SHA256 {
				t.Fatal(issue.File)
			}
			verified++
		}
	}
	if verified < 5 {
		t.Fatal("expected at least five reviewed issue files", verified)
	}
}
