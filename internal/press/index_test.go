package press

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestIndexLifecycle(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	if _, err := BuildIndex(ctx, root); err == nil {
		t.Fatal("empty build")
	}
	r := testImport(t, root, "text", "Ciutat de Vic.\fBarce-\nlona.\fRambla del mitj\f", 1)
	testImport(t, root, "text", "BARCKLONA 1878.\fGirona i ciutat.", 10)
	if _, err := search(ctx, root, Request{Index: "required"}); err == nil {
		t.Fatal("no index")
	}
	report, err := BuildIndex(ctx, root)
	if err != nil || report.Captures != 2 || report.Pages != 5 || report.Terms == 0 || report.Postings < report.Terms {
		t.Fatal(report, err)
	}
	if again, err := BuildIndex(ctx, root); err != nil || report != again {
		t.Fatal(again, err)
	}
	tests := []Request{
		{}, {Page: 2}, {Query: "ciutat"}, {Query: "ciutat", Limit: 1, Offset: 1}, {Query: "Ciutat de Vic", Mode: "phrase"},
		{Query: "Rambla", Street: "La Rambla"}, {Street: "034308"}, {Query: "Barcelona"},
		{Query: "Barcelona", KeepBreaks: true}, {Query: "lona", KeepBreaks: true}, {Query: "Barcelona", OCR: true},
		{Query: "Barcelona Barcelona", OCR: true, Mode: "phrase"}, {Query: "Barcelona 1878", OCR: true},
		{Query: "1878", OCR: true, Engine: "vision"}, {Query: "city"}, {Query: "Ciutat Barcelona", Mode: "any", OCR: true},
		{Query: "Barce", Capture: r.CaptureID, KeepBreaks: true}, {Query: "Vic", Offset: 999999}, {From: "1896-01-01"},
	}
	for _, q := range tests {
		q.Index = "scan"
		scan, err := search(ctx, root, q)
		if err != nil {
			t.Fatal(q, err)
		}
		q.Index = "required"
		idx, err := search(ctx, root, q)
		if err != nil || idx.Index == nil || idx.Index.ID != report.ID {
			t.Fatal(q, err)
		}
		idx.Index = nil
		idx.Pages, idx.Captures = scan.Pages, scan.Captures
		if !reflect.DeepEqual(scan, idx) {
			t.Fatalf("%+v indexed=%+v scan=%+v", q, idx, scan)
		}
	}
	if out, err := search(ctx, root, Request{Query: "Absent"}); err != nil || out.Index == nil || out.Pages != 0 || out.Captures != 0 {
		t.Fatal(out, err)
	}
	testImport(t, root, "text", "Barcelona", 23)
	if _, err := search(ctx, root, Request{Query: "Barcelona", Index: "required"}); err != staleIndex {
		t.Fatal(err)
	}
	if out, err := search(ctx, root, Request{Query: "Barcelona"}); err != nil || !out.Stale || out.Index != nil || out.Total != 2 {
		t.Fatal(out, err)
	}
	update, err := BuildIndex(ctx, root)
	if err != nil || update.ID == report.ID {
		t.Fatal(update, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := BuildIndex(canceled, root); err != context.Canceled {
		t.Fatal(err)
	}
	if out, err := search(ctx, root, Request{Query: "Barcelona"}); err != nil || out.Index.ID != update.ID {
		t.Fatal(out, err)
	}
	if err := os.Remove(filepath.Join(root, folder, r.CaptureID+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := search(ctx, root, Request{Index: "required"}); err != staleIndex {
		t.Fatal(err)
	}
}

func TestIndexRejectsCorruptBlocksAndSources(t *testing.T) {
	root := t.TempDir()
	r := testImport(t, root, "text", "Barcelona", 1)
	if _, err := BuildIndex(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, indexFile)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []int{0, len(b) - 1, len(b) - trailer - 1} {
		bad := slices.Clone(b)
		bad[at] ^= 1
		if err := os.WriteFile(path, bad, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := search(t.Context(), root, Request{Query: "Barcelona"}); err != brokenIndex {
			t.Fatal(at, err)
		}
		if out, err := search(t.Context(), root, Request{Query: "Barcelona", Index: "scan"}); err != nil || out.Total != 1 {
			t.Fatal(out, err)
		}
	}
	if _, err := BuildIndex(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, folder, r.CaptureID+".json")
	st, _ := os.Stat(src)
	raw, _ := os.ReadFile(src)
	raw[len(raw)-2] ^= 1
	if os.Chmod(src, 0600) != nil || os.WriteFile(src, raw, 0600) != nil || os.Chtimes(src, st.ModTime(), st.ModTime()) != nil {
		t.Fatal("fixture setup")
	}
	if _, err := search(t.Context(), root, Request{Query: "Barcelona"}); err == nil {
		t.Fatal("changed source accepted")
	}
	if _, err := BuildIndex(t.Context(), root); err == nil {
		t.Fatal("indexed changed source")
	}
	if got, err := os.ReadFile(path); err != nil || !slices.Equal(got, b) {
		t.Fatal("failed build replaced previous index")
	}
	for _, size := range []uint64{0, 1, 1 << 63} {
		data := binary.AppendUvarint(nil, size)
		data = append(data, 'a', 1, 255)
		if readPostings(t.Context(), data, bucket("a"), make([]uint32, 2), nil, false, nil) == nil {
			t.Fatal("malformed posting")
		}
	}
}

func TestLargeIndexPrunesAndPaginates(t *testing.T) {
	root := t.TempDir()
	for i := 1; i <= 300; i++ {
		text := fmt.Sprintf("Lleida. Registre %d", i)
		if i%100 == 0 {
			text += " Montjuïc"
		}
		_, err := save(t.Context(), root, edition{Schema: version, Source: Source{Newspaper: "Sintètic", IssueDate: "1880-01-01", SourceURL: "https://example.org/page", AccessDate: "2020-01-01", SHA256: snapshot.Hash([]byte(text))}, Origin: "local_import", Engine: "text", Version: "1", FirstPage: 1, Bytes: len(text), Pages: []Page{{i, text}}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := search(t.Context(), root, Request{}); err == nil {
		t.Fatal("scan budget bypassed")
	}
	report, err := BuildIndex(t.Context(), root)
	if err != nil || report.Pages != 300 {
		t.Fatal(report, err)
	}
	out, err := search(t.Context(), root, Request{Query: "Montjuic", Offset: 1, Limit: 1})
	if err != nil || out.Total != 3 || out.Pages != 3 || out.Captures != 3 || out.Rows[0].Page != 200 || *out.Next != 2 {
		t.Fatal(out, err)
	}
	out, err = search(t.Context(), root, Request{Query: "Lleida", Offset: 281, Limit: 20})
	if err != nil || out.Total != 300 || out.Distinct != 300 || out.Next != nil || len(out.Rows) != 19 {
		t.Fatal(out, err)
	}
	for i, row := range out.Rows {
		if row.Page != 282+i || row.Excerpts[0].Match != "Lleida" {
			t.Fatal(row)
		}
	}
}
