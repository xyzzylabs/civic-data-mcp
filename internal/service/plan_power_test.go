package service

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/weather"
)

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

// Use the pinned April city packs together with the native Barcelona captures.
func TestPlanPowerApril(t *testing.T) {
	root := os.Getenv("CIVIC_POWER_STORE")
	if root == "" {
		t.Skip("set CIVIC_POWER_STORE to the mixed April 2025 store")
	}
	local, err := snapshot.List(root)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, s := range local {
		m := s.Source
		if m.DeclaredMonth != "2025-04" || !weather.IsPower(m) {
			continue
		}
		city := m.Profile.City
		ids[city] = s.ID
		q := PlanRequest{City: city, Datasets: []string{"NASA POWER"}, Month: m.DeclaredMonth}
		p, err := PlanQuery(root, q)
		if err != nil || p.Tool != "get_weather_coverage" || p.WeatherArguments == nil || p.WeatherArguments.SnapshotID != s.ID || len(p.Sources) != 1 || p.Sources[0].Points || p.Sources[0].Kind != "power" || len(p.Sources[0].Stations) != 0 {
			t.Fatalf("%s: %+v %v", city, p, err)
		}
		c, err := GetWeatherCoverage(root, *p.WeatherArguments)
		if err != nil || c.Reanalysis == nil || c.Reanalysis.City != city || c.Hours != 720 || len(c.Stations) != 1 || c.Stations[0].Complete != 720 {
			t.Fatalf("%s coverage %+v %v", city, c, err)
		}
		q.Grain = "day"
		p, err = PlanQuery(root, q)
		if err != nil || p.Tool != "join_sources" || p.Arguments == nil || p.Arguments.Station != "" {
			t.Fatalf("%s: %+v %v", city, p, err)
		}
		j, err := JoinSources(root, *p.Arguments)
		if err != nil || j.City != city || j.Buckets != 30 || j.Joint != 30 || j.JointComplete == nil || *j.JointComplete != 30 || len(j.Layers) != 1 || j.Layers[0].Summary.Metrics["complete_hours"] != 720 {
			t.Fatalf("%s: %s buckets %d joint %d %v", city, j.City, j.Buckets, j.Joint, err)
		}
		// Independent sum of the Girona CSV, 31 March 22 UTC through 30 April 21 UTC.
		if city == "girona" && (j.Layers[0].Summary.Metrics["precipitation_hundredths_mm"] != 2903 || c.Stations[0].Wet != 237) {
			t.Fatal(j.Layers[0], c.Stations[0])
		}
	}
	if len(ids) != 15 {
		t.Fatalf("expected 15 municipalities, got %d", len(ids))
	}
	for _, context := range []bool{false, true} {
		expectPlanBlock(t, root, PlanRequest{City: "barcelona", Datasets: []string{"NASA POWER"}, Month: "2025-04", Place: "Eixample", Context: context}, "geometry_required")
	}
	for _, tc := range []struct{ lang, question, kind string }{
		{"en", "NASA POWER weather in Barcelona April 2025", "power"},
		{"es", "tiempo NASA POWER en Girona abril de 2025", "power"},
		{"ca", "temps NASA POWER a Girona abril de 2025", "power"},
		{"ru", "погода NASA в Жироне в апреле 2025", "power"},
		{"en", "weather in Lleida April 2025", "xema"},
	} {
		p, err := PlanQuery(root, PlanRequest{Language: tc.lang, Question: tc.question})
		if err != nil || p.Tool != "get_weather_coverage" || len(p.Sources) != 1 || p.Sources[0].Kind != tc.kind {
			t.Errorf("%s: %+v %v", tc.question, p, err)
		}
	}
	for _, tc := range []struct {
		q                               PlanRequest
		buckets, joint, complete, pairs int
	}{
		{PlanRequest{City: "barcelona", Datasets: []string{"NASA POWER"}, Grain: "month"}, 1, 1, 1, 0},
		{PlanRequest{City: "barcelona", Datasets: []string{"port weather", "NASA POWER"}}, 720, 720, 720, 0},
		{PlanRequest{City: "barcelona", Datasets: []string{"XEMA", "NASA POWER"}, Station: "D5"}, 720, 48, 48, 0},
		{PlanRequest{City: "sabadell", Datasets: []string{"NASA POWER", "XEMA"}}, 720, 50, 48, 0},
		{PlanRequest{City: "barcelona", Datasets: []string{"NASA POWER", "noise"}, District: "02", Context: true}, 720, 720, 720, 0},
		{PlanRequest{City: "reus", Datasets: []string{"air", "NASA POWER"}}, 30, 30, 30, 0},
		{PlanRequest{City: "vic", Datasets: []string{"air", "NASA POWER", "schools", "XEMA"}, PairRadius: 1000, Context: true}, 30, 3, 3, 3},
	} {
		q := tc.q
		q.Month = "2025-04"
		p, err := PlanQuery(root, q)
		if err != nil || p.Tool != "join_sources" || p.Arguments == nil {
			t.Fatalf("%+v: %+v %v", q, p, err)
		}
		j, err := JoinSources(root, *p.Arguments)
		if err != nil || j.City != q.City || j.Buckets != tc.buckets || j.Joint != tc.joint || j.JointComplete == nil || *j.JointComplete != tc.complete || len(j.Pairs) != tc.pairs {
			t.Fatalf("%+v: city %s buckets %d joint %d pairs %d %v", q, j.City, j.Buckets, j.Joint, len(j.Pairs), err)
		}
		i := slices.Index(p.Arguments.IDs, ids[q.City])
		if i < 0 || j.Layers[i].Summary.Metrics["complete_hours"] != 720 || (j.Layers[i].Scope == "time_only") != q.Context || j.Layers[i].Outside != 0 {
			t.Fatalf("unexpected model layer for %+v", q)
		}
		for _, pair := range j.Pairs {
			if pair.Left == i || pair.Right == i {
				t.Fatal("gridded model acquired site geometry")
			}
		}
		replay, err := GetEvidence(root, Lookup{EvidenceID: j.EvidenceID})
		if err != nil || !reflect.DeepEqual(replay.Join, &j) {
			t.Fatalf("replay %+v: %v", q, err)
		}
		bad := *p.Arguments
		if q.Context {
			bad.Context = false
		} else if len(q.Datasets) == 1 {
			bad.Station = "D5"
		} else {
			bad.IDs = slices.Clone(bad.IDs)
			bad.IDs[i] = ids["girona"]
		}
		if _, err := JoinSources(root, bad); err == nil {
			t.Fatalf("invalid join accepted: %+v", bad)
		}
	}
}
