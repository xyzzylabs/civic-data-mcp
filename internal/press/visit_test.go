package press

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type visited struct {
	Hit
	text, query string
	index       int
}

func collectVisits(t *testing.T, root string, q Request, alternatives ...string) (VisitStats, []visited) {
	t.Helper()
	var matches []visited
	stats, err := VisitMatches(t.Context(), root, q, alternatives, func(h Hit, text, query string, index int) error {
		if snapshot.Hash([]byte(text)) != h.PageSHA {
			t.Fatal("wrong original page")
		}
		for _, x := range h.Excerpts {
			if text[x.Start:x.End] != x.Match {
				t.Fatal("wrong source offsets")
			}
		}
		matches = append(matches, visited{h, text, query, index})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return stats, matches
}

func TestVisitMatchesUnion(t *testing.T) {
	root := t.TempDir()
	input := strings.Join([]string{
		"La Rambla de Barcelona, la Rambla del Mitj i la Rambla de Barcklona.",
		"La Rambla de Barcklona i la Ram-\nbla del Mitj.",
		"La Rambla de Barcklona.",
		"La Rambla del Centro. La Rambla del Mitj.",
		"La Rambla del Centre.",
		"La Rambla del vell Centro.",
		"Girona",
	}, "\f")
	testImport(t, root, "text", input, 10)
	testImport(t, root, "text", "Una altra ciutat.", 1)
	report, err := BuildIndex(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	q := Request{Index: "scan", Query: "Rambla de Barcelona", Mode: "phrase", Newspaper: "Butlleti sintetic", From: "1881-01-01", Until: "1881-01-01", OCR: true, Offset: 3, Limit: 1}
	alternatives := []string{"Rambla del Mitj", "Rambla del Centro", "Rambla del Mitj"}
	scan, a := collectVisits(t, root, q, alternatives...)
	q.Index = "required"
	idx, b := collectVisits(t, root, q, alternatives...)
	if !reflect.DeepEqual(a, b) || len(a) != 4 {
		t.Fatalf("scan=%+v index=%+v", a, b)
	}
	if idx.IndexID != report.ID || idx.Stale || idx.Pages != 5 || idx.Captures != 1 || scan.Captures != 2 || scan.IndexID != "" || scan.Pages != 8 {
		t.Fatal(scan, idx)
	}
	for i, k := range []int{0, 1, 0, 1} {
		v := a[i]
		expected := q.Query
		if k > 0 {
			expected = alternatives[k-1]
		}
		if v.index != k || v.query != expected || v.Page != 10+i {
			t.Fatal(v)
		}
	}
	if a[0].Hits != 2 || a[0].ApproximateHits != 1 || a[1].ApproximateHits != 0 || a[1].Excerpts[0].Match != "Ram-\nbla del Mitj" || a[2].ApproximateHits != 1 {
		t.Fatal(a)
	}
	if got := ForEntities(a[1].text); got != "La Rambla de Barcklona i la Rambla del Mitj." {
		t.Fatal(got)
	}
	q.OCR = false
	_, onlyExact := collectVisits(t, root, q, alternatives...)
	if len(onlyExact) != 3 || onlyExact[0].Hits != 1 {
		t.Fatal(onlyExact)
	}
	for _, filter := range []Request{{Until: "1880-12-31"}, {From: "1882-01-01"}, {Newspaper: "Unknown"}, {Engine: "alto"}, {Page: 16}} {
		filter.Query = q.Query
		_, rows := collectVisits(t, root, filter, alternatives...)
		if len(rows) != 0 {
			t.Fatal(filter, rows)
		}
	}
}

func TestVisitMatchesLimitsAndCancellation(t *testing.T) {
	root := t.TempDir()
	testImport(t, root, "text", "Girona\fGerona\fVella plaça", 1)
	if _, err := BuildIndex(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	var aliases []string
	for i := 1; i < 24; i++ {
		aliases = append(aliases, fmt.Sprintf("Nom número %d", i))
	}
	aliases = append(aliases, "Gerona")
	q := Request{Query: "Girona", Index: "required", OCR: true}
	stats, found := collectVisits(t, root, q, aliases...)
	if stats.Pages != 2 || len(found) != 2 || found[1].index != 24 || found[1].ApproximateHits != 0 {
		t.Fatal(stats, found)
	}
	invalid := func(Hit, string, string, int) error { t.Fatal("unexpected callback"); return nil }
	for _, a := range [][]string{append(aliases, "Lleida"), {""}, {"!!!"}, {strings.Repeat("x ", 25)}} {
		if _, err := VisitMatches(t.Context(), root, q, a, invalid); err == nil {
			t.Fatal("invalid alternative")
		}
	}
	if _, err := VisitMatches(t.Context(), root, q, nil, nil); err == nil {
		t.Fatal("missing callback")
	}
	ctx, cancel := context.WithCancel(t.Context())
	count := 0
	_, err := VisitMatches(ctx, root, q, aliases, func(Hit, string, string, int) error { count++; cancel(); return nil })
	if !errors.Is(err, context.Canceled) || count != 1 {
		t.Fatal(err, count)
	}
	if _, err := VisitMatches(ctx, root, q, nil, invalid); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	stop := errors.New("stop")
	_, err = VisitMatches(t.Context(), root, q, nil, func(Hit, string, string, int) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
}

func TestVisitMatchesIntegrity(t *testing.T) {
	root := t.TempDir()
	testImport(t, root, "text", "La Rambla, Vella plaça.", 1)
	if _, err := BuildIndex(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	alt := testImport(t, root, "text", "Rambla del Mitj.", 2)
	q := Request{Query: "La Rambla", Mode: "phrase"}
	stats, found := collectVisits(t, root, q, "Rambla del Mitj")
	if !stats.Stale || stats.IndexID != "" || len(found) != 2 {
		t.Fatal(stats, found)
	}
	q.Index = "required"
	noop := func(Hit, string, string, int) error { return nil }
	if _, err := VisitMatches(t.Context(), root, q, nil, noop); err != staleIndex {
		t.Fatal(err)
	}
	if _, err := BuildIndex(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, folder, alt.CaptureID+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	bad := slices.Clone(data)
	bad[len(bad)-1] ^= 1
	if os.Chmod(path, 0600) != nil || os.WriteFile(path, bad, 0600) != nil || os.Chtimes(path, before.ModTime(), before.ModTime()) != nil {
		t.Fatal("fixture setup")
	}
	if _, err := VisitMatches(t.Context(), root, q, []string{"Rambla del Mitj"}, noop); err == nil {
		t.Fatal("corrupt alternative accepted")
	}
}

func TestForEntities(t *testing.T) {
	for s, want := range map[string]string{
		"Barce-\r\n  lona. Ca\u00adtalu-\nnya": "Barcelona. Catalunya",
		"Sant-Pere. La Rambla":                 "Sant-Pere. La Rambla",
		"Vila-\n\nnova":                        "Vila-\n\nnova",
		"":                                     "", "Barce-": "Barce-",
	} {
		if got := ForEntities(s); got != want {
			t.Errorf("%q => %q, want %q", s, got, want)
		}
	}
}

// Compare the indexed and unindexed paths on the paired 1878 and 1896
// newspaper fixtures. The spelling is attested on a scan and in a PDF layer.
func TestVisitMatchesReal(t *testing.T) {
	root := os.Getenv("CIVIC_TIMELINE_STORE")
	if root == "" {
		t.Skip("set CIVIC_TIMELINE_STORE to the reviewed historical search store")
	}
	aliases := []string{"Rambla del Centro", "Rambla del Mig", "Rambla del mitj"}
	q := Request{Query: "La Rambla", Mode: "phrase", From: "1878-11-01", Until: "1896-07-24", OCR: true, Index: "required"}
	stats, idx := collectVisits(t, root, q, aliases...)
	q.Index = "scan"
	_, scan := collectVisits(t, root, q, aliases...)
	if !reflect.DeepEqual(scan, idx) || stats.IndexID == "" || len(idx) != 2 {
		t.Fatalf("indexed=%d scan=%d", len(idx), len(scan))
	}
	editions := map[string]string{"1878-11-01": "La Campana de Gracia", "1896-07-11": "Lo Teatro Regional"}
	for _, v := range idx {
		date := v.Receipt.Source.IssueDate
		if editions[date] != v.Receipt.Source.Newspaper || v.Page != 1 || v.index != 3 || v.query != aliases[2] || !strings.EqualFold(v.Excerpts[0].Match, v.query) || v.ApproximateHits != 0 {
			t.Fatal(date, v.Page, v.index, v.query, v.Excerpts)
		}
		delete(editions, date)
	}
	q = Request{Query: "Barcelona", From: "1896-07-24", Until: "1896-07-24", Newspaper: "Lo Teatro Regional", Mode: "phrase", OCR: true, Index: "required"}
	_, rows := collectVisits(t, root, q, "BARCKLONA", "La Rambla")
	if len(rows) != 2 || rows[0].index != 0 || rows[0].Hits != 2 || rows[0].ApproximateHits != 1 || rows[0].Excerpts[0].Match != "BARCKLONA" {
		t.Fatal("mixed exact and OCR page lost evidence")
	}
}
