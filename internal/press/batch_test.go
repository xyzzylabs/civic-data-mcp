package press

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func batchJSON(q UABBatch) *bytes.Reader {
	data, _ := json.Marshal(q)
	return bytes.NewReader(data)
}
func TestUABBatchPins(t *testing.T) {
	ctx := t.Context()
	data := []byte("%PDF-1.6 test bytes")
	row, ok := parseUABIssue("teareg_a1896m7d11n231.pdf", snapshot.Hash(data))
	if !ok {
		t.Fatal(row)
	}
	q := UABBatch{Issues: []UABIssue{row}}
	store := t.TempDir()
	dest := filepath.Join(store, "raw")
	calls := 0
	get := func(_ context.Context, u string, limit int64) ([]byte, error) {
		calls++
		if u != row.SourceURL || limit != batchBytes {
			t.Fatal(u, limit)
		}
		return data, nil
	}
	for _, bad := range []UABIssue{{File: "../bad.pdf"}, {File: row.File, SHA256: row.SHA256}, func() UABIssue { v := row; v.SourceURL = "https://example.org/a.pdf"; return v }()} {
		if _, err := fetchUAB(ctx, dest, batchJSON(UABBatch{Issues: []UABIssue{row, bad}}), get); err == nil {
			t.Fatal(bad)
		}
	}
	if calls != 0 {
		t.Fatal("request before validation")
	}
	wrong := row
	wrong.SHA256 = strings.Repeat("a", 64)
	if _, err := fetchUAB(ctx, dest, batchJSON(UABBatch{Issues: []UABIssue{wrong}}), get); err == nil {
		t.Fatal("digest mismatch")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("saved mismatched bytes")
	}
	batch, err := fetchUAB(ctx, dest, batchJSON(q), get)
	if err != nil || !day(batch.AccessDate) || calls != 2 {
		t.Fatal(batch, err)
	}
	if _, err := fetchUAB(ctx, dest, batchJSON(q), get); err == nil || calls != 2 {
		t.Fatal("replaced existing directory")
	}
	if _, err := ImportUAB(ctx, store, dest, batchJSON(q)); err == nil {
		t.Fatal("missing access date")
	}
	batch.Issues[0] = wrong
	if _, err := ImportUAB(ctx, store, dest, batchJSON(batch)); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store, folder)); !os.IsNotExist(err) {
		t.Fatal("unexpected capture")
	}
}

func TestUABLocalTextLayers(t *testing.T) {
	d := os.Getenv("CIVIC_UAB_PDFS")
	if d == "" {
		t.Skip("set CIVIC_UAB_PDFS to a directory with publisher manifests and reviewed PDFs, requires pdftotext")
	}
	q := UABBatch{AccessDate: "2026-12-26"}
	for _, s := range []string{"teareg", "excursionista"} {
		b, err := os.ReadFile(filepath.Join(d, s+".sha256"))
		if err != nil {
			t.Fatal(err)
		}
		issues, _, err := parseUABManifest(s, b)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range issues {
			if s == "teareg" && item.IssueDate >= "1896-07-11" && item.IssueDate <= "1896-07-24" || s == "excursionista" && (item.Edition == "57" || item.Edition == "147") {
				q.Issues = append(q.Issues, item)
			}
		}
	}
	store := t.TempDir()
	out, err := ImportUAB(t.Context(), store, d, batchJSON(q))
	if err != nil || out.Pages != 21 || len(out.Receipts) != 5 {
		t.Fatal(out, err)
	}
	for _, rec := range out.Receipts {
		want := map[string]int{"232": 3, "147": 5}[rec.Source.Edition]
		if want > 0 && (len(rec.EmptyPages) != 1 || rec.EmptyPages[0] != want) || want == 0 && len(rec.EmptyPages) != 0 {
			t.Fatal(rec)
		}
	}
	if _, err := BuildIndex(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	for _, ocr := range []bool{false, true} {
		r, err := search(t.Context(), store, Request{Query: "Barcelona", From: "1896-07-24", OCR: ocr, Index: "required"})
		if err != nil || r.Total != 2 || r.Rows[0].Page != 1 || r.Rows[1].Page != 3 {
			t.Fatal(r, err)
		}
		if ocr && (r.Rows[0].ApproximateHits != 1 || r.Rows[0].Excerpts[0].Match != "BARCKLONA") {
			t.Fatal(r)
		}
	}
}

func TestAHCBMultiWordLink(t *testing.T) {
	html := strings.ReplaceAll(ahcbFixture(1, 1), "Rambla", "Teatro Principal")
	html = strings.ReplaceAll(html, "value=Teatro Principal", `value="Teatro Principal"`)
	rows, _, err := parseAHCB([]byte(html), ahcbRequest{Query: "Teatro Principal", Order: "date-asc", Page: 1})
	if err != nil || len(rows) != 1 || !strings.HasSuffix(rows[0].URL, "?search=Teatro+Principal") {
		t.Fatal(rows, err)
	}
}
