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

func testImport(t *testing.T, root, kind, content string, number int) Receipt {
	t.Helper()
	q := ImportRequest{Source: Source{Newspaper: "Butlletí sintètic", IssueDate: "1881-01-01", SourceURL: "https://example.org/page", AccessDate: "2020-03-01", SHA256: snapshot.Hash([]byte(content))}, Engine: kind, PageNumber: number}
	raw, _ := json.Marshal(q)
	p := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Import(t.Context(), root, p, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTextEditionSearch(t *testing.T) {
	root := t.TempDir()
	input := "Desembre de 1880\nLa ciu-\ntat i l’escola. Ciutat de Vic.\f\fGirona i la ciutat.\f"
	a := testImport(t, root, "text", input, 5)
	b := testImport(t, root, "text", input, 5)
	if a.CaptureID != b.CaptureID || a.Pages != 3 || len(a.EmptyPages) != 1 || a.EmptyPages[0] != 6 {
		t.Fatal(a, b)
	}
	for _, c := range []struct {
		q     Request
		total int
	}{
		{Request{}, 3}, {Request{Query: "CIUTAT"}, 2}, {Request{Query: "ciutat", Page: 5, KeepBreaks: true}, 1},
		{Request{Query: "ciutat i l'escola", Mode: "phrase"}, 1}, {Request{Query: "ciutat i l'escola", Mode: "phrase", KeepBreaks: true}, 0},
		{Request{Query: "ciutat escola"}, 1}, {Request{Query: "girona escola"}, 0}, {Request{Query: "Vic Girona", Mode: "any"}, 2},
		{Request{Query: "girona vic", Mode: "phrase"}, 0}, {Request{Query: "tat"}, 0}, {Request{Query: "sintètic"}, 0},
		{Request{Query: "1880", Until: "1880-12-31"}, 0}, {Request{From: "1881-01-01", Query: "1880", Newspaper: "Butlleti sintetic"}, 1},
		{Request{Capture: a.CaptureID, Page: 6}, 1}, {Request{Query: "Vic", Engine: "vision"}, 0},
	} {
		r, err := search(t.Context(), root, c.q)
		if err != nil || r.Total != c.total || r.Distinct != r.Total {
			t.Errorf("%+v => %v %v", c.q, r, err)
		}
	}
	r, err := search(t.Context(), root, Request{Query: "ciutat", Limit: 1})
	if err != nil || r.Next == nil || *r.Next != 1 || r.Rows[0].Hits != 2 || r.Rows[0].Page != 5 {
		t.Fatal(r, err)
	}
	x := r.Rows[0].Excerpts[0]
	if x.Line != 2 || x.Match != "ciu-\ntat" || input[x.Start:x.End] != x.Match {
		t.Fatal(x)
	}
	next, err := search(t.Context(), root, Request{Query: "ciutat", Offset: *r.Next})
	if err != nil || next.Next != nil || next.Rows[0].Page != 7 {
		t.Fatal(next, err)
	}
}
func TestChronologyAndExcerpts(t *testing.T) {
	root := t.TempDir()
	a := testImport(t, root, "text", "Barcelona. Barcelona! Barcelona, Barcelona.", 20)
	testImport(t, root, "text", "Barcelona", 19)
	r, err := search(t.Context(), root, Request{Query: "Barcelona"})
	if err != nil || r.Total != 2 || r.Rows[0].Page != 19 || r.Rows[1].NextExcerpt == nil || *r.Rows[1].NextExcerpt != 3 {
		t.Fatal(r, err)
	}
	last, err := search(t.Context(), root, Request{Query: "Barcelona", Page: 20, Capture: a.CaptureID, ExcerptOffset: 3})
	if err != nil || last.Rows[0].Hits != 4 || last.Rows[0].NextExcerpt != nil || len(last.Rows[0].Excerpts) != 1 || last.Rows[0].Excerpts[0].Start != 33 {
		t.Fatal(last, err)
	}
	if _, err := search(t.Context(), root, Request{Query: "Barcelona", ExcerptOffset: 3}); err == nil {
		t.Fatal("unscoped offset")
	}
}

func TestNewspaperStreetAndDate(t *testing.T) {
	root := t.TempDir()
	text := "Di-\nari. Un altre Carrer de l’Almirall Cer-\nvera, 4.\fRambla del mitj"
	testImport(t, root, "text", text, 1)
	for _, key := range []string{"Carrer de Pepe Rubianes", "010900", "Carrer de l'Almirall Cervera"} {
		r, err := search(t.Context(), root, Request{Street: key})
		if err != nil || r.Total != 1 {
			t.Fatal(key, r, err)
		}
		h := r.Rows[0]
		if h.Street.Entity.Text != "Carrer de l’Almirall Cer-\nvera" || h.Street.Status != "unknown" || text[h.Street.Start:h.Street.End] != h.Street.Entity.Text || h.Excerpts[0].Match != h.Street.Entity.Text {
			t.Fatal(h)
		}
	}
	if r, err := search(t.Context(), root, Request{Street: "La Rambla", Query: "Diari"}); err != nil || r.Total != 0 {
		t.Fatal(r, err)
	}
	if r, err := search(t.Context(), root, Request{Street: "034308"}); err != nil || r.Total != 1 || r.Rows[0].Page != 2 {
		t.Fatal(r, err)
	}
}
func TestALTO(t *testing.T) {
	head := "<alto><Description>Secret Metadata</Description><Layout><Page PHYSICAL_IMG_NR=\"53\"><TextBlock><TextLine>"
	tail := "</TextLine></TextBlock></Page></Layout></alto>"
	sample := head + "<String CONTENT=\"Desem\"/><HYP CONTENT=\"-\"/></TextLine><TextLine><String CONTENT=\"bre\"/><String CONTENT=\"de\"/><String CONTENT=\"1880\"/>" + tail
	root := t.TempDir()
	testImport(t, root, "alto", sample, 1)
	r, err := search(t.Context(), root, Request{Mode: "phrase", Query: "desembre de 1880"})
	if err != nil || r.Total != 1 || r.Rows[0].Page != 1 || r.Rows[0].Excerpts[0].Match != "Desem-\nbre de 1880" {
		t.Fatal(r, err)
	}
	if r, err := search(t.Context(), root, Request{Query: "secret"}); err != nil || r.Total != 0 {
		t.Fatal(r, err)
	}
	for _, v := range []string{
		"<!DOCTYPE alto>" + sample, head + "<String CONTENT=\"a\"><String CONTENT=\"b\"/></String>" + tail,
		head + "<String xmlns=\"other\" CONTENT=\"oops\"/>" + tail, head + "<String CONTENT=\"a\" CONTENT=\"b\"/>" + tail,
		head + "<String/>" + tail, strings.Replace(sample, "</alto>", "<Layout/></alto>", 1), "<alto/>", "<html>not XML</html>", "<alto><Layout><Page></Page>",
	} {
		if _, err := altoPages([]byte(v)); err == nil {
			t.Fatal("accepted malformed layout", v)
		}
	}
}

func TestImportValidation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "input")
	if err := os.WriteFile(path, []byte("body"), 0600); err != nil {
		t.Fatal(err)
	}
	q := ImportRequest{Source: Source{Newspaper: "Test", IssueDate: "1862-01-01", SourceURL: "https://example.org/page?id=27", AccessDate: "2020-01-12", SHA256: snapshot.Hash([]byte("other"))}, Engine: "tesseract"}
	p, _ := json.Marshal(q)
	if _, err := Import(t.Context(), root, path, bytes.NewReader(p)); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal("must check pin before OCR", err)
	}
	for _, s := range []string{"", "http://example.org/", "https://user@example.org/path", "https://example.org/?token=secret", "https://127.0.0.1/x", "https://localhost/x"} {
		q.SourceURL = s
		if q.Source.validate() == nil {
			t.Fatal("accepted unsafe URL")
		}
	}
	for _, raw := range []string{"<html>unavailable", "{\"error\":1}", "%PDF-1.6", "a\x00b", strings.Repeat("a\f", 101)} {
		if _, err := textPages([]byte(raw)); err == nil {
			t.Fatal("accepted non-text or too many pages")
		}
	}
	for _, r := range []Request{{Query: "!!"}, {Mode: "phrase"}, {Mode: "OR"}, {Limit: 21}, {Page: -1}, {Offset: -1}, {Until: "1900-02-29"}, {From: "1900-05-01", Until: "1900-04-30"}, {Capture: "../"}, {Engine: "shell"}} {
		if _, err := search(t.Context(), root, r); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	if _, err := os.Stat(filepath.Join(root, folder)); !os.IsNotExist(err) {
		t.Fatal("invalid import or search wrote state")
	}
}

func TestCaptureAndIntegrity(t *testing.T) {
	root := t.TempDir()
	q := Capture{LCCN: "sn83025138", IssueDate: "1909-07-30", Page: 1, DryRun: true}
	calls := 0
	text := "The morning bulletin from the coast\nNews from the harbour and the city council\n"
	reader := func(ctx context.Context, u string, limit int64) ([]byte, error) {
		calls++
		if u != "https://oregonnews.uoregon.edu/lccn/sn83025138/1909-07-30/ed-1/seq-1/ocr.txt" || limit != maxPage {
			t.Fatal(u, limit)
		}
		return []byte(text), nil
	}
	if p, err := capture(t.Context(), root, q, reader); err != nil || p.Receipt != nil || calls != 0 {
		t.Fatal(p, err)
	}
	for _, bad := range []Capture{{LCCN: "../"}, {LCCN: q.LCCN, IssueDate: "1930-01-01", Page: 1}, {LCCN: q.LCCN, IssueDate: q.IssueDate, Page: 201}, {LCCN: q.LCCN, IssueDate: "1909-02-30", Page: 1}} {
		if _, err := capture(t.Context(), root, bad, reader); err == nil || calls != 0 {
			t.Fatal(bad)
		}
	}
	q.DryRun = false
	q.Expected = strings.Repeat("0", 64)
	if _, err := capture(t.Context(), root, q, reader); err == nil || calls != 1 {
		t.Fatal(err)
	}
	q.Expected = snapshot.Hash([]byte(text))
	p, err := capture(t.Context(), root, q, reader)
	if err != nil || p.Receipt == nil || p.Receipt.Source.SHA256 != q.Expected {
		t.Fatal(err)
	}
	r, err := search(t.Context(), root, Request{Query: "Harbour"})
	if err != nil || r.Total != 1 || r.Rows[0].PageSHA != q.Expected || calls != 2 {
		t.Fatal(r, err)
	}
	for _, bad := range []string{"Page not found", "Service temporarily unavailable\n" + text, "<!DOCTYPE html>" + text, "Access denied\n" + text} {
		if validPageText([]byte(bad)) {
			t.Fatal("accepted a publisher error")
		}
	}
	path := filepath.Join(root, folder, p.Receipt.CaptureID+".json")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := search(t.Context(), root, Request{Query: "absent"}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	if _, err := capture(t.Context(), root, q, reader); err == nil {
		t.Fatal("conflicting capture overwritten")
	}
}
