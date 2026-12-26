package indicators

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func intentFor(q FindQuery) FoundSource {
	o := FoundSource{Request: q}
	o.interpret([]sampleView{{place: "l hospitalet de llobregat"}, {place: "sant vicenc dels horts"}, {place: "castelldefels"}})
	return o
}

func TestFindIntent(t *testing.T) {
	for _, c := range []struct{ question, id, period string }{
		{"Registered rental contracts in Sant Vicenç dels Horts", "dwellings", "latest"},
		{"CAT112 incidents in Castelldefels in November 2026", "reported_incidents", "2026-11"},
		{"Incidentes del CAT112 en Castelldefels en marzo de 2024", "reported_incidents", "2024-03"},
		{"Инциденты CAT112 в Castelldefels за 2026-11", "reported_incidents", "2026-11"},
		{"Consum d’electricitat per sector a L’Hospitalet de Llobregat el 2024", "consumption", "2024"},
		{"Municipal waste per person per day in Castelldefels", "mass_per_resident_day", "latest"},
		{"Отходы на жителя в год в Castelldefels", "mass_per_resident_year", "latest"},
		{"Recollida selectiva per habitant i any a Castelldefels", "separate_collection_mass_per_resident_year", "latest"},
		{"Rainfall in Castelldefels, full history", "precipitation", "all"},
		{"Температура воздуха в Castelldefels", "air_temperature", "latest"},
	} {
		got := intentFor(FindQuery{Question: c.question})
		if got.Measurement != c.id || got.Period != c.period || got.Place == "" || len(got.Reasons) != 0 {
			t.Errorf("%s: %+v", c.question, got)
		}
	}
}

func TestFindIntentRequiresClarification(t *testing.T) {
	for _, q := range []FindQuery{
		{Question: "Electricity consumption by sector"},
		{Question: "CAT112 incidents in Castelldefels", Place: "Sant Vicenç dels Horts"},
		{Question: "CAT112 incidents in Castelldefels and Barcelona"},
		{Question: "Electricity consumption in Castelldefels in 2024", Period: "2025"},
		{Question: "Latest electricity consumption in Castelldefels", Period: "2024"},
		{Question: "Договоры аренды в Castelldefels", Measurement: "reported_incidents"},
		{Question: "Electricity consumption and rainfall in Castelldefels"},
		{Question: "CAT112 incidents in Castelldefels in January"},
		{Question: "CAT112 incidents in Castelldefels 2026-13"},
		{Question: "Electricity consumption in Castelldefels 2024–2025"},
		{Question: "Electricity consumption in Castelldefels 2024-04-15"},
		{Question: "Dwellings in Sant Vicenç dels Horts"},
		{Question: "Consumption in Castelldefels"},
		{Question: "Incidents in Castelldefels"},
		{Question: "Waste per capita in Castelldefels"},
		{Question: "Monthly electricity consumption in Castelldefels"},
		{Question: "CAT112 incidents in Castelldefels %"},
		{Question: "Waste separately collected per day per capita in Castelldefels"},
		{Question: "Wind power production in Castelldefels"},
	} {
		got := intentFor(q)
		if len(got.Reasons) == 0 {
			t.Errorf("unjustified intent %+v: %+v", q, got)
		}
	}
}

func TestFindQueryBounds(t *testing.T) {
	for _, q := range []FindQuery{{}, {Question: "???"}, {Question: strings.Repeat("ø", 241)}, {Question: "a\nb"}, {Question: "ok", Period: "0000"}, {Question: "ok", Minimum: 101}, {Question: "ok", Period: "2025-13"}} {
		if _, err := (library{}).findSource(t.Context(), t.TempDir(), q); err == nil || !strings.Contains(err.Error(), "short question") {
			t.Fatalf("expected early rejection for %+v: %v", q, err)
		}
	}
}

func syntheticView(id string) sampleView {
	s := &SemanticSource{Reference: Reference{ID: strings.Repeat(id, 64), Portal: "generalitat", Dataset: "series", Date: "2026-12-01", Title: "Rainfall"}, Availability: "sampled", indexed: &portalcatalog.Entry{}}
	columns := []string{"municipality", "year", "rain_mm", "flag"}
	s.names(columns)
	p := portals.Result{Request: portals.Request{Portal: s.Portal, DatasetID: s.Dataset, Columns: columns, Limit: 1}, Sources: []portals.Source{{AccessDate: s.Date}, {AccessDate: "2026-12-02"}},
		Rows: []map[string]any{{"municipality": "Hospitalet de Llobregat, l'", "year": "2024", "rain_mm": "0"}}}
	w := sampleWindow{IDs: []string{strings.Repeat(map[string]string{"1": "a", "2": "b"}[id], 64)}, Pages: []portals.Result{p}}
	scope, place := singlePlace(w)
	return sampleView{source: s, window: w, scope: scope, place: place}
}

func TestFindWindowsAndProjection(t *testing.T) {
	a, b := syntheticView("1"), syntheticView("2")
	hits := catalogWindows([]SemanticSource{*a.source}, []sampleWindow{a.window})
	if len(hits) != 1 || hits[0].place != "l hospitalet de llobregat" {
		t.Fatalf("bad geography: %+v", hits)
	}
	q := SelectionQuery{CatalogID: strings.Repeat("c", 64), Directories: []string{strings.Repeat("d", 64)}, Measurement: "precipitation", Period: "2024"}
	if reason := planWindows(&q, []sampleView{b, a}); reason != "" {
		t.Fatal(reason)
	}
	if len(q.Keys) != 2 || !q.Keys[0].Scope || q.Keys[1].Period != "year" || q.Candidates[0].ID != a.source.ID || !slices.Equal(q.Candidates[0].Flags, []string{"flag"}) {
		t.Fatal(q)
	}
	a.window.Pages[0].Request.ResourceID = "other"
	if len(catalogWindows([]SemanticSource{*a.source}, []sampleWindow{a.window})) != 0 {
		t.Fatal("crossed resource")
	}
	p := b.window.Pages[0]
	p.Rows = []map[string]any{{"municipality": "another city"}}
	b.window.Pages = append(b.window.Pages, p)
	if _, place := singlePlace(b.window); place != "" {
		t.Fatal("mixed municipal rows")
	}
}

func TestFindRejectsUnsafeProjections(t *testing.T) {
	for _, c := range []struct {
		reason string
		change func(*sampleView)
	}{
		{"ambiguous_saved_pages", func(v *sampleView) { v.window.Ambiguous = true }},
		{"quality_column_missing", func(v *sampleView) { p := &v.window.Pages[0]; p.Request.Columns = p.Request.Columns[:3] }},
		{"unsupported_filter", func(v *sampleView) { v.window.Pages[0].Request.Filters = map[string]string{"year": "2021"} }},
		{"unreviewed_dimension", func(v *sampleView) { p := &v.window.Pages[0]; p.Request.Columns = append(p.Request.Columns, "sex") }},
		{"noncontiguous_pages", func(v *sampleView) { v.window.Pages = append(v.window.Pages, v.window.Pages[0]) }},
	} {
		v := syntheticView("1")
		c.change(&v)
		if _, got := v.plan("precipitation"); got != c.reason {
			t.Errorf("got %q want %q", got, c.reason)
		}
	}
}

func TestFindRankIsNotPermissionToSelect(t *testing.T) {
	v := syntheticView("1")
	entries := []SemanticSource{*v.source}
	for i := 0; i < 16; i++ {
		entries = append(entries, SemanticSource{Reference: Reference{ID: fmt.Sprint(i), Title: "Rainfall"}})
	}
	o := intentFor(FindQuery{Question: "Rainfall", Place: "L'Hospitalet de Llobregat"})
	ready := o.discover(entries, []sampleView{v, v})
	if len(ready) != 2 || len(o.Matches) != 10 || o.Total != 17 || o.Matches[0].ID != v.source.ID || o.SelectedID != "" {
		t.Fatalf("bad discovery %+v", o)
	}
	q := SelectionQuery{Measurement: o.Measurement}
	if got := planWindows(&q, ready); got != "multiple_saved_windows" {
		t.Fatal(got)
	}
}

func TestFindPortalHintOnlyRanksRelatedMetadata(t *testing.T) {
	entries := []SemanticSource{
		{Reference: Reference{ID: "a", Portal: "north", Title: "Precipitation"}, Measures: []Measure{{Role: "measurement", Field: "rain_mm", ID: "precipitation"}}},
		{Reference: Reference{ID: "b", Portal: "south", Title: "Monthly rainfall"}},
		{Reference: Reference{ID: "c", Portal: "south", Title: "Library of South"}},
	}
	o := intentFor(FindQuery{Question: "Lluvia en South"})
	ready := o.discover(entries, nil)
	if len(ready) != 0 || len(o.Matches) != 2 || o.Matches[0].ID != "b" || !slices.Contains(o.Matches[0].Evidence, "requested_portal") || o.Selection != nil {
		t.Fatalf("portal hint must rank local metadata without authorizing it: %+v", o)
	}
}
