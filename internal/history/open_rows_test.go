package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestDiscoverOpenRows(t *testing.T) {
	root := t.TempDir()
	if ids, choose, err := DiscoverOpenRows(root); err != nil || len(ids) != 0 || choose {
		t.Fatal(ids, choose, err)
	}
	dir := filepath.Join(root, "portal-pages")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".pending-xyz"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 4; i > 0; i-- {
		id := fmt.Sprintf("%064x", i)
		ids = append(ids, id)
		if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(ids)
	if got, choose, err := DiscoverOpenRows(root); err != nil || choose || !slices.Equal(ids, got) {
		t.Fatal(got, choose, err)
	}
	stop := func(OpenRow) error { t.Fatal("unverified row"); return nil }
	if _, err := VisitOpenRows(t.Context(), root, nil, stop); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	ids = append(ids, fmt.Sprintf("%064x", 5))
	if err := os.WriteFile(filepath.Join(dir, ids[4]+".json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got, choose, err := DiscoverOpenRows(root); err != nil || !choose || len(got) != 0 {
		t.Fatal(got, choose, err)
	}
	if targets, err := VisitOpenRows(t.Context(), root, nil, stop); err != nil || len(targets) != 0 {
		t.Fatal(targets, err)
	}
	for _, bad := range [][]string{ids, {ids[0], ids[0]}, {"../target"}} {
		if _, err := VisitOpenRows(t.Context(), root, bad, stop); err == nil || err.(*snapshot.Error).Code != "invalid_request" {
			t.Fatal(err)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := VisitOpenRows(canceled, root, nil, stop); err != context.Canceled {
		t.Fatal(err)
	}
	linked := t.TempDir()
	if err := os.Symlink(dir, filepath.Join(linked, "portal-pages")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DiscoverOpenRows(linked); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestOpenRowPublicLabels(t *testing.T) {
	x := newEntityIndex(nil)
	roads, err := newStreetIndex(nil)
	if err != nil {
		t.Fatal(err)
	}
	tg := targets{registers: registers{cities: map[string]registerRow{"08019": {name: "Barcelona", code: "08019"}}}}
	for _, s := range []string{"Ajuntament de Barcelona", "Biblioteca de Catalunya", "Universitat de Barcelona", "Barcelona City Council", "Biblioteca de l'Institut d'Estudis Catalans"} {
		if _, ok := tg.openLink(x, roads, Link{Kind: "organization", Value: s}); !ok {
			t.Error(s)
		}
	}
	for _, s := range []string{"", "Unknown department", "Unknown Name", "AMB", "Biblioteca de Catalunya; Parlament de Catalunya", "Barcelona City Council / Unknown", "Biblioteca de Catalunya i Parlament de Catalunya", "Parlament de Catalunya, Barcelona", "Club de Barcelona@", "Biblioteca de Catalunya\n"} {
		if _, ok := tg.openLink(x, roads, Link{Kind: "organization", Value: s}); ok {
			t.Error(s)
		}
	}
	if v, ok := (&targets{}).openLink(x, roads, Link{Kind: "municipality", Basis: "ine_code", Value: "08019"}); !ok || v.Code != "08019" || v.Name != "Barcelona" {
		t.Fatal(v, ok)
	}
	for _, q := range []struct{ kind, basis, v, code string }{
		{"municipality", "ine_code", "08019", "08019"},
		{"municipality", "ine_code", "08020", ""},
		{"municipality", "name_match", "Gerona", "17079"},
		{"municipality", "name_match", "Barcelona / Girona", ""},
		{"street", "name_match", "La Rambla", "034308"},
		{"street", "name_match", "La Rambla, 7", ""},
	} {
		got, ok := tg.openLink(x, roads, Link{Kind: q.kind, Basis: q.basis, Value: q.v})
		if ok != (q.code != "") || got.Code != q.code {
			t.Fatal(q, got)
		}
	}
}

func TestOpenRowPeriods(t *testing.T) {
	publication := portals.Result{Portal: "generalitat", Request: portals.Request{DatasetID: "t3s8-kna9"}}
	invitation := portals.Result{Portal: "aoc", Request: portals.Request{DatasetID: "769d7434-8a6b-4df8-8881-64ac278572a1", ResourceID: "60308845-bcba-4f74-ae1f-bf10f171b8bd"}}
	if d := openRowDate(publication, map[string]any{"any": "1934", "any_cercador": "1934"}); d == nil || d.Role != "publication_year" || d.Start != "1934-01-01" || d.End != "1934-12-31" || d.Precision != "year" {
		t.Fatal(d)
	}
	if d := openRowDate(invitation, map[string]any{"DATA": "2021-01-22T00:00:00"}); d == nil || d.Role != "invitation_date" || d.Start != "2021-01-22" || d.End != d.Start || d.Precision != "day" {
		t.Fatal(d)
	}
	for _, r := range []map[string]any{{"any": "1938", "any_cercador": "1939"}, {"any": "1932-1934"}, {"any": "2021"}, {"any_cercador": "1938"}, {"DATA": "2021-02-29T00:00:00"}, {"DATA": "2021-01-01T10:50:00"}, {"DATA": "2020-01-01T00:00:00"}, {"access_date": "1934-01-01"}} {
		if openRowDate(publication, r) != nil || openRowDate(invitation, r) != nil {
			t.Fatal(r)
		}
	}
	invitation.Request.ResourceID = ""
	if openRowDate(invitation, map[string]any{"DATA": "2021-01-22T00:00:00"}) != nil {
		t.Fatal("wrong resource")
	}
	if openRowDate(portals.Result{Portal: "aoc", Request: publication.Request}, map[string]any{"any": "1934"}) != nil {
		t.Fatal("wrong portal")
	}
}

func TestOpenRowsReal(t *testing.T) {
	root := os.Getenv("CIVIC_TIMELINE_STORE")
	if root == "" {
		t.Skip("set CIVIC_TIMELINE_STORE to the reviewed four-page store")
	}
	ids, choose, err := DiscoverOpenRows(root)
	if err != nil || choose || len(ids) != 4 {
		t.Fatal(ids, choose, err)
	}
	var rows []OpenRow
	pages, err := VisitOpenRows(t.Context(), root, nil, func(r OpenRow) error { rows = append(rows, r); return nil })
	if err != nil || len(pages) != 4 {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, r := range rows {
		l := r.Link
		counts[l.Name]++
		if l.Dataset == "t3s8-kna9" && l.Column == "exemplar_f_sic" {
			if l.Row == 2 || l.Basis != "holding_institution_name" || r.Date == nil || r.Date.Role != "publication_year" {
				t.Fatal(l.Row)
			}
			if l.Name == "Biblioteca de Catalunya" && map[int]string{4: "1938", 5: "1934"}[l.Row] != r.Date.Text {
				t.Fatal(l.Row, r.Date)
			}
		}
		if l.Name == "Ajuntament de Barcelona" && (l.Column != "NOM_ENS_QUE_EL_FORMA" || r.Date != nil) {
			t.Fatal(l.Row, r.Date)
		}
		if l.Name == "Ajuntament de Castelldefels" && (r.Date == nil || r.Date.Role != "invitation_date") {
			t.Fatal(l.Row, r.Date)
		}
	}
	if counts["Biblioteca de Catalunya"] != 2 || counts["Parlament de Catalunya"] != 2 || counts["Ajuntament de Barcelona"] != 1 || counts["Ajuntament de Castelldefels"] != 5 {
		t.Fatal(counts)
	}
	slices.Reverse(ids)
	var direct []OpenRow
	_, err = VisitOpenRows(t.Context(), root, ids, func(r OpenRow) error { direct = append(direct, r); return nil })
	if err != nil || !reflect.DeepEqual(direct, rows) {
		t.Fatal(err)
	}
	stop := errors.New("stop")
	_, err = VisitOpenRows(t.Context(), root, ids, func(OpenRow) error { return stop })
	if err != stop {
		t.Fatal(err)
	}
	t.Logf("%d whole-cell matches from %d verified pages", len(rows), len(pages))
}
