package press

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/publichttp"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestAHCBPreview(t *testing.T) {
	tool := AHCBTool()
	got, err := tool.Run(t.TempDir(), []byte(`{"query":"La Rambla","from":"1896-07-01","until":"1896-07-31","max_pages":2,"dry_run":true}`))
	if err != nil {
		t.Fatal(err)
	}
	r := got.(ahcbResults)
	if !r.DryRun || r.Status != "preview" || len(r.Rows) != 0 || len(r.Pages) != 2 || r.Pages[1].SHA256 != "" || r.Pages[1].URL != "https://ahcbdigital.bcn.cat/ca/hemeroteca/cerca-avancada?content=La+Rambla&order=date-asc&page=2&since=01%2F07%2F1896&until=31%2F07%2F1896" {
		t.Fatal(r)
	}
	for _, q := range []string{
		`{"dry_run":true}`,
		`{"query":"","dry_run":true}`,
		`{"query":"?id=27","dry_run":true}`,
		`{"query":"X","page":0,"dry_run":true}`,
		`{"query":"X","max_pages":6,"dry_run":true}`,
		`{"query":"X","from":"1896-02-31","dry_run":true}`,
		`{"query":"X","from":"1896-03-01","until":"1896-02-28","dry_run":true}`,
		`{"query":"X","collection":"Unknown","dry_run":true}`,
		`{"query":"X","order":"custom","dry_run":true}`,
	} {
		if _, err := tool.Run("", []byte(q)); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
}

func ahcbFixture(page, total int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<input name=page value="%d"><input name=order value="date-asc">
	<input name=content value=Rambla><input name=since value=""><input name=until value="">
	<i data-slug=content data-value=Rambla></i>
	<p class="hits">Mostrant %d-%d de %d exemplars disponibles</p>`, page, (page-1)*12+1, min(page*12, total), total)
	if total == 0 {
		b.WriteString("<p>No hi ha resultats amb aquestes característiques</p>")
	}
	if total > 12 {
		fmt.Fprintf(&b, `<span class="page-indicator">Pàgina %d de %d</span>`, page, (total+11)/12)
	}
	for i := (page-1)*12 + 1; i <= min(page*12, total); i++ {
		fmt.Fprintf(&b, `<div class="publication-component">
		<a href="https://ahcbdigital.bcn.cat/ca/hemeroteca/detall/ahcb-d%06d?search=Rambla">
		<span class="title">Seny &amp; paper</span><span class="date">01-07-1896</span></a></div>`, i)
	}
	return b.String()
}

func TestAHCBPagination(t *testing.T) {
	for _, total := range []int{0, 1, 12, 13, 60, 61} {
		calls := 0
		fetch := func(_ context.Context, u string, limit int64) ([]byte, error) {
			calls++
			if limit != ahcbBytes || !strings.HasSuffix(u, fmt.Sprintf("page=%d", calls)) {
				t.Fatal(u, limit)
			}
			return []byte(ahcbFixture(calls, total)), nil
		}
		r, err := searchAHCB(t.Context(), ahcbRequest{Query: "Rambla", MaxPages: 5}, fetch)
		if err != nil || r.Total != total || r.TotalPages != (total+11)/12 || calls != min(max(1, r.TotalPages), 5) || len(r.Rows) != min(60, total) || (r.Next == 6) != (total == 61) || r.Status != "publisher_reported" {
			t.Fatal(total, r, err)
		}
		if total > 0 && (r.Rows[0].Title != "Seny & paper" || r.Rows[0].IssueDate != "1896-07-01") {
			t.Fatal(r.Rows[0])
		}
	}
}

func TestAHCBRejectsInconsistentPages(t *testing.T) {
	first := ahcbFixture(1, 13)
	last := ahcbFixture(2, 13)
	zero := ahcbFixture(1, 0)
	for _, pair := range [][2]string{
		{"maintenance", ""},
		{strings.Replace(zero, "No hi ha", "No", 1), ""},
		{strings.Replace(first, "data-value=Rambla", "data-value=Gràcia", 1), ""},
		{strings.Replace(first, "name=since value=\"\"", "name=since value=\"01/04/1924\"", 1), ""},
		{strings.Replace(first, "01-07-1896", "31-02-1896", 1), ""},
		{strings.Replace(first, "1-12", "1-10", 1), ""},
		{strings.Replace(first, "Pàgina 1", "Pàgina 2", 1), ""},
		{strings.Replace(first, "ahcbdigital.bcn.cat", "other.example", 1), ""},
		{strings.Replace(first, "?search=Rambla", "?search=Rambla&amp;another=1", 1), ""},
		{strings.Replace(first, "?search=Rambla", "?search=Gracia", 1), ""},
		{strings.Replace(first, "ahcb-d000002", "ahcb-d000001", 1), ""},
		{first, strings.Replace(last, "ahcb-d000013", "ahcb-d000001", 1)},
		{first, first}, {first, ahcbFixture(2, 14)},
	} {
		n := 0
		r, err := searchAHCB(t.Context(), ahcbRequest{Query: "Rambla", MaxPages: 2}, func(context.Context, string, int64) ([]byte, error) { n++; return []byte(pair[n-1]), nil })
		if err == nil || len(r.Rows) > 0 {
			t.Fatal("expected failure without partial results", r)
		}
	}
	q := ahcbRequest{Query: "Rambla"}
	_, err := searchAHCB(t.Context(), q, func(context.Context, string, int64) ([]byte, error) {
		return nil, &publichttp.PortalLocation{URL: "https://other.example"}
	})
	if err == nil {
		t.Fatal("accepted redirect")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := searchAHCB(ctx, q, nil); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestAHCBPartialDates(t *testing.T) {
	q := ahcbRequest{From: "1973-04-04", Until: "1973-05-21"}
	for _, d := range []string{"00-04-1973", "00-00-1973", "00-00-0000"} {
		if iso, ok := q.date(d); !ok || iso != "" {
			t.Fatal(d, iso)
		}
	}
	for _, d := range []string{"00-06-1973", "00-00-1972", "00-14-1973", "03-04-1973", "22-05-1973", "31-04-1973"} {
		if _, ok := q.date(d); ok {
			t.Fatal("unexpected date", d)
		}
	}
}

func TestAHCBReal(t *testing.T) {
	dir := os.Getenv("CIVIC_AHCB_FIXTURES")
	if dir == "" {
		t.Skip("set CIVIC_AHCB_FIXTURES to the saved AHCB results")
	}
	for _, tc := range []struct {
		q                 ahcbRequest
		files             []string
		total, rows, next int
	}{
		{ahcbRequest{Query: "Rambla", From: "1896-07-01", Until: "1896-07-31", MaxPages: 2}, []string{"r1896-1.html", "r1896-2.html"}, 150, 24, 3},
		{ahcbRequest{Query: "Rambla", From: "1896-07-01", Until: "1896-07-31", Page: 2}, []string{"r1896-2.html"}, 150, 12, 3},
		{ahcbRequest{Query: "Rambla", Order: "title-asc"}, []string{"r1.html"}, 107721, 12, 2},
		{ahcbRequest{Query: "Rambla", Order: "title-asc", From: "1837-09-01", Until: "1837-09-30", Collection: "Diario de Barcelona", MaxPages: 5}, []string{"rambla.html"}, 0, 0, 0},
	} {
		var hashes []string
		r, err := searchAHCB(t.Context(), tc.q, func(_ context.Context, _ string, _ int64) ([]byte, error) {
			if len(hashes) >= len(tc.files) {
				t.Fatal("unexpected page request")
			}
			b, err := os.ReadFile(filepath.Join(dir, tc.files[len(hashes)]))
			hashes = append(hashes, snapshot.Hash(b))
			return b, err
		})
		if err != nil || len(r.Pages) != len(tc.files) || len(r.Rows) != tc.rows || r.Total != tc.total || r.Next != tc.next {
			t.Fatal(tc.files, err, r.Total, len(r.Rows), r.Next)
		}
		for i, p := range r.Pages {
			if p.SHA256 != hashes[i] || !day(p.AccessDate) {
				t.Fatal(p)
			}
		}
		if r.Total == 107721 && (r.Rows[9].SourceDate != "00-04-1973" || r.Rows[9].IssueDate != "") {
			t.Fatal(r.Rows[9])
		}
		if len(r.Rows) == 24 && (r.Rows[0].ID != "ahcb-d051073" || r.Rows[12].ID != "ahcb-d061754" || r.Rows[12].Page != 2 || r.Rows[12].IssueDate != "1896-07-03") {
			t.Fatal(r.Rows[0], r.Rows[12])
		}
	}
}
