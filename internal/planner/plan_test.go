package planner

import (
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	_ "github.com/xyzzylabs/civic-data-mcp/internal/packs" // Select the full vocabulary for these compatibility tests.
)

func TestPlanVocabulary(t *testing.T) {
	for _, q := range []PlanRequest{
		{Question: "Show me noise and bikes in April 2025"},
		{Question: "ruido y bicicletas en abril de 2025", Language: "es"},
		{Question: "Soroll i bicicletes a l’abril del 2025", Language: "ca"},
		{Question: "Уровень шума и доступность велосипедов в апреле 2025 года", Language: "ru"},
		{Question: "LAeq + Bicing 2025-04"},
		{Question: "weather", Datasets: []string{"noise", "bikes"}, Month: "2025-04"},
	} {
		var p PlanResult
		words := p.calendar(&q)
		ids := p.topics(&q, words, planningLexicon(q.Language, q.City, nil), nil)
		if q.Month != "2025-04" || len(p.Issues) != 0 || !slices.Equal(ids, []string{catalog.NoiseID, catalog.BicingStatusID}) {
			t.Errorf("%+v gave %v %+v", q, ids, p.Issues)
		}
	}
}

func TestPlanCityWeather(t *testing.T) {
	src := PlanSource{Kind: "pack-weather", City: "girona", Grain: "hour", SnapshotID: strings.Repeat("a", 64)}
	p := PlanResult{Status: "blocked"}
	p.planProfile(PlanRequest{Month: "2025-04"}, src)
	if p.Status != "ready" || p.Tool != "get_weather_coverage" || p.WeatherArguments == nil || p.WeatherArguments.SnapshotID != src.SnapshotID || p.WeatherArguments.Start != "2025-04-01T00:00:00+02:00" || p.WeatherArguments.End != "2025-05-01T00:00:00+02:00" {
		t.Fatal(p)
	}
	for _, q := range []PlanRequest{{}, {Month: "2025-04", Grain: "day"}, {Month: "2025-04", Radius: 500}} {
		p := PlanResult{Status: "blocked"}
		p.planProfile(q, src)
		if p.Status != "blocked" || p.WeatherArguments != nil || len(p.Issues) == 0 {
			t.Fatal(p)
		}
	}
}

func TestPlanMunicipalRules(t *testing.T) {
	air := PlanSource{SnapshotID: strings.Repeat("a", 64), Kind: "air", City: "example", Grain: "day"}
	xema := PlanSource{SnapshotID: strings.Repeat("b", 64), Kind: "xema", City: "example", Grain: "hour", Stations: []string{"AA"}}
	dir := PlanSource{SnapshotID: strings.Repeat("c", 64), Kind: "xema-stations", City: "example"}
	schools := PlanSource{SnapshotID: strings.Repeat("d", 64), Kind: "schools", City: "example", Edition: "2024"}
	for _, tc := range []struct {
		q                PlanRequest
		sources          []PlanSource
		wantGrain, issue string
	}{
		{PlanRequest{Month: "2025-04"}, []PlanSource{xema, air}, "day", ""},
		{PlanRequest{Month: "2025-04", Grain: "hour"}, []PlanSource{xema, air}, "", "unsupported_grain"},
		{PlanRequest{Month: "2025-04", Station: "X4"}, []PlanSource{air, xema}, "", "station_required"},
		{PlanRequest{Month: "2025-04", PairRadius: 200}, []PlanSource{xema, dir}, "", "invalid_pairs"},
		{PlanRequest{Month: "2025-04"}, []PlanSource{air, schools}, "", "area_required"},
		{PlanRequest{Month: "2025-04", PairRadius: 200}, []PlanSource{air, schools}, "day", ""},
		{PlanRequest{Month: "2025-04", PairRadius: 200}, []PlanSource{xema, dir, schools}, "hour", ""},
		{PlanRequest{Year: "2024", PairRadius: 200}, []PlanSource{schools, dir}, "snapshot", ""},
		{PlanRequest{Month: "2025-04", PairRadius: 200, Grain: "snapshot"}, []PlanSource{schools, air}, "snapshot", ""},
		{PlanRequest{Month: "2025-04", Lat: 41.9, Lon: 0, Radius: 500}, []PlanSource{xema, air}, "", "invalid_circle"},
		{PlanRequest{Month: "2025-04", Lat: 41.5, Lon: -1, Radius: 10}, []PlanSource{air}, "", "invalid_circle"},
	} {
		p := PlanResult{Status: "blocked", Sources: tc.sources}
		p.municipalJoin(tc.q)
		if tc.issue != "" {
			if p.Arguments != nil || p.Status != "blocked" || !slices.ContainsFunc(p.Issues, func(i PlanIssue) bool { return i.Code == tc.issue }) {
				t.Errorf("%+v wanted %q, got %+v", tc.q, tc.issue, p)
			}
			continue
		}
		if p.Status != "ready" || p.Tool != "join_sources" || p.Arguments == nil || p.Arguments.Grain != tc.wantGrain || p.Arguments.PairRadius != tc.q.PairRadius {
			t.Errorf("%+v wanted %q, got %+v", tc.q, tc.wantGrain, p)
		}
	}
}

func TestPlanPowerScope(t *testing.T) {
	model := PlanSource{SnapshotID: strings.Repeat("a", 64), Kind: "power", City: "example", Grain: "hour"}
	air := PlanSource{SnapshotID: strings.Repeat("b", 64), Kind: "air", City: "example", Grain: "day"}
	for _, tc := range []struct {
		q                PlanRequest
		sources          []PlanSource
		wantGrain, issue string
	}{
		{PlanRequest{Grain: "month"}, []PlanSource{model}, "month", ""},
		{PlanRequest{Station: "AA"}, []PlanSource{model}, "", "unused_station"},
		{PlanRequest{Lat: 41.9, Lon: 2.1, Radius: 500, Context: true}, []PlanSource{model}, "", "geometry_required"},
		{PlanRequest{Lat: 41.9, Lon: 2.1, Radius: 500}, []PlanSource{air, model}, "", "context_required"},
		{PlanRequest{Lat: 41.9, Lon: 2.1, Radius: 500, Context: true}, []PlanSource{air, model}, "day", ""},
		{PlanRequest{Grain: "hour"}, []PlanSource{model, air}, "", "unsupported_grain"},
		{PlanRequest{PairRadius: 500, Context: true}, []PlanSource{model, air}, "", "invalid_pairs"},
	} {
		tc.q.Month = "2025-04"
		p := PlanResult{Status: "blocked", Sources: tc.sources}
		p.municipalJoin(tc.q)
		if tc.issue != "" {
			if p.Status != "blocked" || p.Arguments != nil || !slices.ContainsFunc(p.Issues, func(i PlanIssue) bool { return i.Code == tc.issue }) {
				t.Errorf("%+v wanted %q, got %+v", tc.q, tc.issue, p)
			}
		} else if p.Status != "ready" || p.Tool != "join_sources" || p.Arguments == nil || p.Arguments.Grain != tc.wantGrain || p.Arguments.Station != "" {
			t.Errorf("%+v wanted %q, got %+v", tc.q, tc.wantGrain, p)
		}
	}
}
