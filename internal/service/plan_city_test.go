package service

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// Use the registered tools so station, radius and argument schemas are
// exercised as well as the planner's routing and dependency selection.
func TestPlanCataloniaJoins(t *testing.T) {
	root := os.Getenv("CIVIC_CATALONIA_STORE")
	if root == "" {
		t.Skip("set CIVIC_CATALONIA_STORE to the reviewed Catalonia releases")
	}
	planner := Tools[slices.IndexFunc(Tools, func(t Tool) bool { return t.Name == "plan_query" })]
	join := Tools[slices.IndexFunc(Tools, func(t Tool) bool { return t.Name == "join_sources" })]
	for _, tc := range []struct {
		q              PlanRequest
		grain, station string
		kinds          []string
	}{
		{PlanRequest{City: "girona", Datasets: []string{"air", "weather"}, Month: "2025-04", Place: "Esc. de Música Municipal de Girona", Radius: 500}, "day", "XJ", []string{"air", "xema", "schools", "xema-stations"}},
		{PlanRequest{City: "vic", Datasets: []string{"air", "weather"}, Month: "2025-04", Place: "08031034", Radius: 500}, "day", "XO", []string{"air", "xema", "schools", "xema-stations"}},
		{PlanRequest{Question: "air quality and weather in Girona April 2025"}, "day", "XJ", []string{"air", "xema"}},
		{PlanRequest{Question: "качество воздуха и погода в Жироне в апреле 2025", Language: "ru", PairRadius: 1000}, "day", "XJ", []string{"air", "xema", "xema-stations"}},
		{PlanRequest{Question: "qualitat de l'aire i escoles a Girona a l'abril de 2025", Language: "ca", Place: "Escola Eiximenis", Radius: 1500}, "day", "", []string{"air", "schools"}},
		{PlanRequest{Question: "meteorología y calidad del aire en Lérida abril de 2025", Language: "es", Station: "YJ", PairRadius: 1000}, "day", "YJ", []string{"xema", "air", "xema-stations"}},
		{PlanRequest{Question: "schools and weather stations in Olot 2024", PairRadius: 500}, "snapshot", "", []string{"schools", "xema-stations"}},
		{PlanRequest{Question: "weather in Olot April 2025", Lat: 42.18, Lon: 2.49, Radius: 5000}, "hour", "YB", []string{"xema", "xema-stations"}},
		{PlanRequest{Question: "air quality in Reus April 2025", Lat: 41.15, Lon: 1.10, Radius: 5000}, "day", "", []string{"air"}},
		{PlanRequest{City: "mataro", Datasets: []string{"schools", "air", "weather stations"}, Month: "2025-04", Grain: "snapshot", PairRadius: 1000}, "snapshot", "", []string{"schools", "air", "xema-stations"}},
	} {
		raw, err := json.Marshal(tc.q)
		if err != nil {
			t.Fatal(err)
		}
		response, err := planner.Run(root, raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		p := response.(PlanResult)
		j := p.Arguments
		if p.Status != "ready" || p.Tool != "join_sources" || j == nil || j.Station != tc.station || j.Grain != tc.grain || j.PairRadius != tc.q.PairRadius || j.Radius != tc.q.Radius || len(p.Sources) != len(tc.kinds) {
			t.Fatalf("%s: %+v %+v", raw, p, j)
		}
		for i, s := range p.Sources {
			if s.Kind != tc.kinds[i] || s.City != p.Sources[0].City || s.SnapshotID != j.IDs[i] || s.Kind == "schools" && s.Edition != "2024" {
				t.Fatalf("%s: %+v", raw, p.Sources)
			}
		}
		args, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = join.Run(root, args); err != nil {
			t.Fatalf("%s: %v", args, err)
		}
	}
	for _, tc := range []struct {
		q     PlanRequest
		issue string
	}{
		{PlanRequest{Question: "air and weather in Girona April 2025", Grain: "hour"}, "unsupported_grain"},
		{PlanRequest{Question: "air and weather in Lleida April 2025"}, "station_required"},
		{PlanRequest{Question: "weather in Girona April 2025", Station: "DM"}, "station_required"},
		{PlanRequest{Question: "weather in Girona April 2025", Context: true}, "pack_scope"},
		{PlanRequest{Question: "schools and air in Reus April 2025"}, "area_required"},
		{PlanRequest{Question: "air and weather in Girona and Lleida April 2025"}, "conflicting_city"},
	} {
		expectPlanBlock(t, root, tc.q, tc.issue)
	}
}
