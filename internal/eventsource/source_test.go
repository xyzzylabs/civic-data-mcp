package eventsource

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestBibliography(t *testing.T) {
	entries, err := index()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		u, err := url.Parse(e.URL)
		if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" && e.Format != "link" || seen[e.ID] || e.ID == "" || e.Topic == "" || e.Publisher == "" {
			t.Fatal(e)
		}
		seen[e.ID] = true
		switch u.Hostname() {
		case "avarchives.icrc.org":
			if e.Category != ReferenceOnly || e.Publisher != "icrc" || e.canCapture() || e.Format != "link" {
				t.Fatal(e)
			}
		case "justicia.gencat.cat", "www.uoc.edu", "www.ub.edu", "www.rtve.es", "www.barcelona.cat", "historia.tmb.cat", "dades.ajuntament.barcelona.cat", "ajuntament.barcelona.cat", "bid.barcelonaturisme.com", "media-edg.barcelona.cat", "bcnroc.ajuntament.barcelona.cat", "diposit.ub.edu":
		default:
			t.Fatal(u)
		}
		if _, err := time.Parse(time.DateOnly, e.Reviewed); err != nil {
			t.Fatal(e)
		}
		if e.Format != "link" && e.Marker == "" {
			t.Fatal(e)
		}
	}
}

func TestIndexedAliases(t *testing.T) {
	for _, q := range []string{"Ciutadella park", "Temple d'August", "exposició 1888", "Jocs Olímpics 1992", "bombardeig aeri 17 març 1938"} {
		got, err := Local(t.Context(), t.TempDir(), Request{Query: q}, "", "")
		if err != nil || got.Total == 0 {
			t.Fatal(q, err)
		}
	}
}

func TestDistinguishAttacks(t *testing.T) {
	root := t.TempDir()
	for _, q := range []string{"March 1938", "bombardejos març 1938", "bombardeo marzo 1938"} {
		got, err := Local(t.Context(), root, Request{Query: q}, "", "")
		if err != nil || len(got.Rows) != 3 || got.Total != 4 {
			t.Fatal(q, got, err)
		}
		for _, r := range got.Rows {
			if r.Status != "reference_only" || r.Reference.ID == "naval-tv" || r.Data != nil || !strings.HasPrefix(r.Reference.Period, "1938-03-") {
				t.Fatal(r)
			}
		}
	}
	for _, q := range []Request{{Query: ""}, {Query: "Temple", Publisher: "https://example.org"}, {Query: "a", ID: "../"}, {Query: "q", Offset: -1}, {Query: "q", Limit: 4}} {
		if _, err := Local(t.Context(), root, q, "", ""); err == nil {
			t.Fatal(q)
		}
	}
	if got, err := Local(t.Context(), root, Request{Query: "air raids"}, "1938-03-19", ""); err != nil || got.Total != 0 {
		t.Fatal(got, err)
	}
	if got, err := Local(t.Context(), root, Request{Query: "naval"}, "", ""); err != nil || got.Total != 1 || got.Rows[0].Reference.ID != "naval-tv" {
		t.Fatal(got, err)
	}
}

func TestTMBMetadataAndIntegrity(t *testing.T) {
	root := t.TempDir()
	q := Request{Query: "Lesseps 1924", Publisher: "tmb", DryRun: true}
	calls := 0
	get := func(_ context.Context, u string, limit int64) ([]byte, error) {
		if u != "https://historia.tmb.cat/100-anys-metro/en/chronology/" || limit != 2<<20 {
			t.Fatal(u, limit)
		}
		calls++
		return []byte(`<title>Chronology</title><div class="event-group"><h3 class="event-year">1924</h3><div id="event-1" class="event-item"><span class="event-date">December 30.</span><div class="event-description">Lesseps and Catalunya</div><script>hidden</script></div></div>
    <div class="event-group"><h3 class="event-year">1992</h3><div id="event-2" class="event-item"><div class="event-description">Lesseps since 1924</div></div></div>`), nil
	}
	r, err := run(t.Context(), root, q, "", "", get)
	if err != nil || calls != 0 || r.Rows[0].Status != "planned" {
		t.Fatal(r, err)
	}
	q.DryRun = false
	r, err = run(t.Context(), root, q, "", "", get)
	if err != nil || calls != 1 || r.Rows[0].Status != "online_metadata" {
		t.Fatal(r, err)
	}
	first := r.Rows[0]
	if first.Data == nil || first.Data.EventCount != 1 || first.Data.Events[0].Date != "1924-12-30" || strings.Contains(first.Data.Events[0].Text, "hidden") {
		t.Fatal(first)
	}
	r, err = run(t.Context(), root, q, "", "", get)
	if err != nil || calls != 1 || r.Rows[0].Status != "saved_metadata" {
		t.Fatal(r, err)
	}
	q.Refresh = true
	r, err = run(t.Context(), root, q, "", "", func(context.Context, string, int64) ([]byte, error) { return nil, errors.New("no public page") })
	if err != nil || r.Rows[0].Status != "saved_refresh_failed" || r.Rows[0].Capture != first.Capture {
		t.Fatal(r, err)
	}
	path := filepath.Join(root, folder, first.Capture+".json")
	if os.Chmod(path, 0600) != nil || os.WriteFile(path, []byte("{}"), 0600) != nil {
		t.Fatal(path)
	}
	if _, err := Local(t.Context(), root, q, "", ""); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
}

func TestPopulationDatesAndCounts(t *testing.T) {
	item := entry{Reference: Reference{ID: "padro-report", Format: "report"}, Marker: "poblacion"}
	page := []byte("<title>Población a 01/01/2024</title><p>Barcelona registra 1.234.567 habitantes</p>")
	got, err := parse(item, page)
	if err != nil || got.AsOf != "2024-01-01" || got.Residents != 1234567 {
		t.Fatal(got, err)
	}
	m, err := parse(item, append(page, []byte("<p>1.200.000 personas</p>")...))
	if err != nil || m.Residents != 0 {
		t.Fatal(m, err)
	}
	if _, err := parse(item, []byte("<title>Error</title><p>Unknown page</p>")); err == nil {
		t.Fatal("missing source accepted")
	}
	if r, err := Local(t.Context(), t.TempDir(), Request{Query: "padró"}, "2026-07-01", ""); err != nil || r.Total != 0 {
		t.Fatal(r, err)
	}
}

func TestSavedBarcelona(t *testing.T) {
	root := os.Getenv("CIVIC_EVENT_STORE")
	if root == "" {
		t.Skip("requires saved Barcelona metadata")
	}
	for _, q := range []Request{{Query: "padró 2026"}, {Query: "Lesseps 1924"}, {Query: "temple", Publisher: "muhba"}, {Query: "naval", Publisher: "rtve"}, {Query: "1929", Publisher: "rtve"}} {
		got, err := Local(t.Context(), root, q, "", "")
		if err != nil || got.Total == 0 {
			t.Fatal(q, got, err)
		}
		for _, r := range got.Rows {
			if r.Status != "saved_metadata" || r.Data == nil || r.Data.Title == "" {
				t.Fatal(q, r)
			}
			if r.Reference.ID == "padro-report" && (r.Data.AsOf != "2026-01-01" || r.Data.Residents != 1729963) {
				t.Fatal(r.Data)
			}
			if r.Reference.ID == "metro" && (r.Data.EventCount != 1 || r.Data.Events[0].Date != "1924-12-30") {
				t.Fatal(r.Data)
			}
		}
	}
}

func TestReferenceOnlyIsAlwaysLocal(t *testing.T) {
	root := t.TempDir()
	noNetwork := func(context.Context, string, int64) ([]byte, error) {
		t.Fatal("reference-only network read")
		return nil, nil
	}
	for _, q := range []Request{
		{Publisher: "icrc", Query: "Barcelona 1938"},
		{ID: "icrc-barcelona-1938", Query: "Cruz Roja", Refresh: true},
		{Publisher: "icrc", Query: "МККК Барселона", DryRun: true},
	} {
		p, err := run(t.Context(), root, q, "1938-01-01", "1938-12-31", noNetwork)
		if err != nil || p.Total != 1 || len(p.Rows) != 1 {
			t.Fatal(q, p, err)
		}
		row := p.Rows[0]
		r := row.Reference
		if row.Status != "reference_only" || row.Data != nil || row.Capture != "" || row.SHA != "" || row.Access != "" || r.Terms != "https://avarchives.icrc.org/UsingTerms" || r.Credit == "" || r.Category != ReferenceOnly || r.Period != "1938" || r.URL != "https://avarchives.icrc.org/Picture/24921" {
			t.Fatal(row)
		}
	}
	for _, args := range [][3]string{{"17 March 1938", "", ""}, {"1938", "1938-03-16", "1938-03-18"}, {"Barcelona", "1939-01-01", ""}, {"refugees", "", ""}} {
		p, err := run(t.Context(), root, Request{Publisher: "icrc", Query: args[0]}, args[1], args[2], noNetwork)
		if err != nil || p.Total != 0 {
			t.Fatal(args, p, err)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	leads, err := ReuseLeads([]string{"Barcelona 1938", "icrc"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range leads {
		if r.Publisher == "icrc" {
			t.Fatal("reference leaked into replacement workflow")
		}
	}
}

func TestLinkCannotBeUpgradedByLocalMetadata(t *testing.T) {
	entries, err := index()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Format != "link" {
			continue
		}
		t.Run(e.ID, func(t *testing.T) {
			root := t.TempDir()
			_, err := save(root, record{Version: version, ID: e.ID, URL: e.URL, Access: "2026-01-01T00:00:00Z", SHA: snapshot.Hash([]byte("fiction")), Data: Metadata{Title: "Synthetic metadata"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := saved(root, entries); err == nil {
				t.Fatal("a manual link accepted a forged cache")
			}
		})
	}
}
