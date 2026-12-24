package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
	"github.com/xyzzylabs/civic-data-mcp/internal/places"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

func expectPlanBlock(t *testing.T, root string, q PlanRequest, want string) {
	t.Helper()
	p, err := PlanQuery(root, q)
	if err != nil || p.Status != "blocked" || p.Tool != "" || p.Arguments != nil || p.DataArguments != nil || p.MapArguments != nil || p.WeatherArguments != nil || !slices.ContainsFunc(p.Issues, func(i PlanIssue) bool { return i.Code == want }) {
		t.Fatalf("%+v wanted %q, got %+v %v", q, want, p, err)
	}
}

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

func TestPlanFailsClosed(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		q    PlanRequest
		code string
	}{
		{PlanRequest{}, "dataset_required"},
		{PlanRequest{Question: "noise and schools in April 2025"}, "unrecognized_terms"},
		{PlanRequest{Question: "weather 2025-04"}, "ambiguous_dataset"},
		{PlanRequest{Question: "traffic April 2025"}, "ambiguous_dataset"},
		{PlanRequest{Question: "noise April 2025"}, "missing_source"},
		{PlanRequest{Question: "noise April 2025", Month: "2024-04"}, "conflicting_month"},
		{PlanRequest{Question: "noise 2025-13"}, "invalid_month"},
		{PlanRequest{Question: "noise 2025-04 and 2025-05"}, "multiple_months"},
		{PlanRequest{Question: "compare wet and dry noise April 2025"}, "comparison_requested"},
		{PlanRequest{Question: "noise", SnapshotIDs: []string{strings.Repeat("a", 64)}}, "unknown_snapshot"},
		{PlanRequest{Question: "noise", Lat: 41.4, Lon: 2.1}, "radius_required"},
		{PlanRequest{Question: "noise", District: "05", Lat: 41.4, Lon: 2.1, Radius: 10}, "invalid_circle"},
		{PlanRequest{Question: "noise", District: "05", Place: "Eixample"}, "conflicting_area"},
	} {
		expectPlanBlock(t, root, tc.q, tc.code)
	}
}

func TestPlanRoad(t *testing.T) {
	root := t.TempDir()
	id := prepareRoad(t, root)
	q := PlanRequest{Question: "estado del tráfico en abril de 2024", Language: "es"}
	expectPlanBlock(t, root, q, "road_clock_required")
	q.Clock = planZone
	p, err := PlanQuery(root, q)
	if err != nil || p.Status != "ready" || p.Tool != "join_sources" || p.Arguments == nil || p.DataArguments != nil || !slices.Equal(p.Arguments.IDs, []string{id}) || !p.Sources[0].Synthetic {
		t.Fatalf("%+v %v", p, err)
	}
	raw, err := json.Marshal(p.Arguments)
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(Tools, func(tool Tool) bool { return tool.Name == p.Tool })
	if _, err = Tools[idx].Run(root, raw); err != nil {
		t.Fatal(err)
	}
	q.Radius, q.Lat, q.Lon = 500, 41.39, 2.17
	expectPlanBlock(t, root, q, "missing_source")
	q = PlanRequest{Question: "road traffic 2025-04", Clock: planZone}
	expectPlanBlock(t, root, q, "outside_coverage")
	q.SnapshotIDs = []string{id}
	expectPlanBlock(t, root, q, "incompatible_snapshot")
}

func TestPlanRevisions(t *testing.T) {
	root := t.TempDir()
	first := prepare(t, root, fixture.Rows).SnapshotID
	prepare(t, root, strings.ReplaceAll(fixture.Rows, ",41", ",31"))
	q := PlanRequest{Datasets: []string{"synthetic-noise"}, Month: "2026-01"}
	expectPlanBlock(t, root, q, "ambiguous_edition")
	q.SnapshotIDs = []string{first}
	p, err := PlanQuery(root, q)
	if err != nil || p.Arguments == nil || !slices.Equal(p.Arguments.IDs, q.SnapshotIDs) {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err = JoinSources(root, *p.Arguments); err != nil {
		t.Fatal(err)
	}
}

func importPlanPack(t *testing.T, root string, s packs.Source, b []byte) string {
	t.Helper()
	dir := t.TempDir()
	pin, file := filepath.Join(dir, "pin.json"), filepath.Join(dir, s.Input.File)
	doc, err := json.Marshal(map[string]any{"access_date": s.AccessDate, "inputs": []snapshot.Pin{s.Input}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(pin, doc, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	v, err := snapshot.Import(root, pin, file, s.Month, s.Adapter())
	if err != nil {
		t.Fatal(err)
	}
	return v.ID
}

func TestPlanPack(t *testing.T) {
	root := t.TempDir()
	b := []byte("tree,date\n4,2025-03-31\n5,2025-04-01\n6,\n")
	for _, city := range []string{"example", "other"} {
		s := packs.Source{DatasetID: "pack:" + city + ":trees", AccessDate: "2026-12-18", Publisher: "Synthetic fixture", Input: snapshot.Pin{File: "trees.csv", SHA256: snapshot.Hash(b), Synthetic: true},
			Profile: &snapshot.Profile{City: city, Title: "Trees", Aliases: map[string][]string{"es": {"árboles"}}, Columns: []string{"tree", "date"}, Date: "date"}}
		importPlanPack(t, root, s, b)
	}
	q := PlanRequest{Question: "Árboles en abril de 2025", Language: "es"}
	expectPlanBlock(t, root, q, "ambiguous_dataset")
	q.City = "example"
	p, err := PlanQuery(root, q)
	if err != nil || p.Status != "ready" || p.Tool != "query_data" || p.DataArguments == nil || p.Arguments != nil || len(p.Issues) != 0 || !p.DataArguments.Prefix {
		t.Fatalf("%+v %v", p, err)
	}
	result, err := QueryData(root, *p.DataArguments)
	if err != nil || result.Matched != 1 || result.Rows[0][0] != "5" || result.DatasetID != "pack:example:trees" {
		t.Fatalf("%+v %v", result, err)
	}
	q.Question = "Árboles en Barcelona"
	expectPlanBlock(t, root, q, "conflicting_city")
}

func TestPlanRealPack(t *testing.T) {
	root := os.Getenv("CIVIC_PLAN_STORE")
	if root == "" {
		t.Skip("set CIVIC_PLAN_STORE to a local Barcelona store with the audited editions")
	}
	pack, err := packs.Load("../../examples/xema-points.json")
	if err != nil {
		t.Fatal(err)
	}
	src, ok := pack.Find("xema-points")
	if !ok {
		t.Fatal("missing XEMA profile")
	}
	local, err := snapshot.List(root)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(local, func(s snapshot.Snapshot) bool { return s.Source.Input.SHA256 == src.Input.SHA256 })
	if i < 0 {
		t.Fatal("install the captured XEMA station table")
	}
	_, _, raw, err := snapshot.LoadSource(root, local[i].ID)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	id := importPlanPack(t, dir, src, raw)
	for _, term := range []string{"punts XEMA", "puntos XEMA", "XEMA points", src.DatasetID} {
		p, err := PlanQuery(dir, PlanRequest{Question: term})
		if err != nil || p.Status != "ready" || p.Tool != "query_data" || p.DataArguments == nil || p.DataArguments.SnapshotID != id {
			t.Fatalf("%+v %v", p, err)
		}
		v, err := QueryData(dir, *p.DataArguments)
		if err != nil || v.Matched != local[i].Source.Counts.Rows || len(v.Rows) == 0 {
			t.Fatalf("%+v %v", v, err)
		}
		t.Logf("%s selected %d XEMA rows", term, v.Matched)
	}
	expectPlanBlock(t, dir, PlanRequest{Question: "XEMA points April 2025"}, "pack_date_required")
}

func TestPlanRealBarcelona(t *testing.T) {
	root := os.Getenv("CIVIC_PLAN_STORE")
	if root == "" {
		t.Skip("set CIVIC_PLAN_STORE to a local Barcelona store with the audited editions")
	}
	for _, tc := range []struct {
		q     PlanRequest
		kinds []string
	}{
		{PlanRequest{Question: "noise and bikes in April 2025", Lat: 41.387, Lon: 2.17, Radius: 500}, []string{"noise", "bicing", "equipment", "positions"}},
		{PlanRequest{Question: "soroll i Bicing a l'abril de 2025", Place: "Eixample", Language: "ca"}, []string{"noise", "bicing", "districts", "equipment", "positions"}},
		{PlanRequest{Question: "estado del tráfico en abril de 2025", District: "02", Clock: planZone}, []string{"traffic", "districts", "road-map"}},
		{PlanRequest{Question: "noise and port weather 2025-04", District: "01", Context: true}, []string{"noise", "dispensari", "districts", "equipment"}},
		{PlanRequest{Question: "daily weather and XEMA in April 2025", Station: "D5", City: "barcelona"}, []string{"daily", "xema"}},
		{PlanRequest{Question: "traffic counts in April 2025", District: "02"}, []string{"gauge-values", "districts", "gauge-sites"}},
		{PlanRequest{Question: "electricity April 2025"}, []string{"electricity"}},
		{PlanRequest{Question: "concerts 2024"}, []string{"concerts"}},
	} {
		t.Run(tc.q.Question, func(t *testing.T) {
			p, err := PlanQuery(root, tc.q)
			if err != nil || p.Status != "ready" || p.Tool != "join_sources" || p.Arguments == nil {
				t.Fatalf("%+v %v", p, err)
			}
			again, err := PlanQuery(root, tc.q)
			if err != nil || !reflect.DeepEqual(p, again) {
				t.Fatalf("non-deterministic plan %+v %v", again, err)
			}
			var kinds []string
			for _, s := range p.Sources {
				kinds = append(kinds, s.Kind)
				if s.Synthetic {
					t.Fatal("synthetic data")
				}
			}
			if !slices.Equal(kinds, tc.kinds) {
				t.Fatalf("%v vs %v", kinds, tc.kinds)
			}
			v, err := JoinSources(root, *p.Arguments)
			if err != nil || v.Joint == 0 || v.EvidenceID == "" {
				t.Fatalf("join failed %v, joint %d", err, v.Joint)
			}
			t.Logf("%v %s matched %d/%d", kinds, p.Arguments.Grain, v.Joint, v.Buckets)
		})
	}
	expectPlanBlock(t, root, PlanRequest{Question: "port weather April 2025", District: "01"}, "context_required")
	expectPlanBlock(t, root, PlanRequest{Question: "daily weather April 2025", Station: "D5", Grain: "hour"}, "unsupported_grain")
	expectPlanBlock(t, root, PlanRequest{Question: "XEMA 2025-04", City: "barcelona"}, "station_required")
}

func TestPlanSchema(t *testing.T) {
	root := t.TempDir()
	prepareRoad(t, root)
	i := slices.IndexFunc(Tools, func(tool Tool) bool { return tool.Name == "plan_query" })
	if i < 0 {
		t.Fatal("missing plan_query")
	}
	tool := Tools[i]
	schema, err := tool.Output.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`{"question":"road traffic 2024-04","road_clock":"Europe/Madrid","grain":"day"}`,
		`{"question":"traffic 2024-04"}`,
		`{"question":"шум в апреле 2025","language":"ru"}`,
		`{"question":"road traffic near a missing landmark","radius_m":500}`,
	} {
		ans, err := tool.Run(root, []byte(q))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(ans)
		if err != nil {
			t.Fatal(err)
		}
		var object any
		if err = json.Unmarshal(raw, &object); err != nil {
			t.Fatal(err)
		}
		if err = schema.Validate(object); err != nil {
			t.Fatalf("%s %v", raw, err)
		}
	}
	_, err = tool.Run(root, []byte(`{"question":"road traffic","radius_m":0}`))
	code(t, err, "invalid_request")
}

func cityTable(t *testing.T, root, city, topic, year string, aliases map[string][]string) string {
	t.Helper()
	b := []byte("name,lat,lon\nCentre Mar,41.98,2.82\nCentre Nord,41.99,2.82\n")
	src := packs.Source{DatasetID: "pack:" + city + ":" + topic, AccessDate: "2026-12-23", Publisher: "Synthetic fixture", Input: snapshot.Pin{File: topic + year + ".csv", SHA256: snapshot.Hash(b), Synthetic: true},
		Profile: &snapshot.Profile{City: city, Edition: year, Title: city + " " + topic, Aliases: aliases, Columns: []string{"name", "lat", "lon"}, Label: "name", Latitude: "lat", Longitude: "lon"}}
	return importPlanPack(t, root, src, b)
}

func TestPlanCitySelection(t *testing.T) {
	root := t.TempDir()
	ids := map[string]string{}
	for _, city := range []string{"girona", "mataro", "lleida", "tarragona", "l-hospitalet-de-llobregat", "sant-cugat-del-valles", "vilanova-i-la-geltru"} {
		ids[city] = cityTable(t, root, city, "xema-stations", "", map[string][]string{"en": {"weather stations"}, "ca": {"estacions meteorològiques"}, "es": {"estaciones meteorológicas"}})
	}
	bcn := prepareRoad(t, root)
	for _, tc := range []struct {
		city string
		q    PlanRequest
	}{
		{"girona", PlanRequest{Question: "weather stations in Girona"}},
		{"girona", PlanRequest{Question: "estaciones meteorológicas en Gerona", Language: "es"}},
		{"girona", PlanRequest{Question: "метеостанции в Жироне", Language: "ru"}},
		{"girona", PlanRequest{Question: "weather stations", SnapshotIDs: []string{ids["girona"]}}},
		{"mataro", PlanRequest{Question: "estacions meteorològiques a Mataró", Language: "ca"}},
		{"mataro", PlanRequest{City: "Mataró", Datasets: []string{"weather stations"}}},
		{"lleida", PlanRequest{Question: "estaciones meteorológicas en Lérida"}},
		{"tarragona", PlanRequest{Question: "pack:tarragona:xema-stations"}},
		{"l-hospitalet-de-llobregat", PlanRequest{Question: "weather stations in L'Hospitalet de Llobregat"}},
		{"l-hospitalet-de-llobregat", PlanRequest{Question: "estacions meteorològiques a l’Hospitalet"}},
		{"sant-cugat-del-valles", PlanRequest{Question: "Sant Cugat del Vallès weather stations"}},
		{"vilanova-i-la-geltru", PlanRequest{Question: "estacions meteorològiques de Vilanova i la Geltrú"}},
	} {
		p, err := PlanQuery(root, tc.q)
		if err != nil || p.Status != "ready" || p.Tool != "query_data" || p.DataArguments == nil || p.DataArguments.SnapshotID != ids[tc.city] || p.Sources[0].City != tc.city {
			t.Fatalf("%+v for %+v: %v", p, tc.q, err)
		}
		rows, err := QueryData(root, *p.DataArguments)
		if err != nil || rows.Matched != 2 {
			t.Fatalf("rows %d err %v", rows.Matched, err)
		}
	}
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations"}, "ambiguous_dataset")
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations in Girona and Mataró"}, "conflicting_city")
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations in Mataró", City: "girona"}, "conflicting_city")
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations in Girona", SnapshotIDs: []string{ids["mataro"]}}, "conflicting_city")
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations in Girona", SnapshotIDs: []string{bcn}}, "conflicting_city")
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations", City: "barcelona", SnapshotIDs: []string{ids["lleida"]}}, "conflicting_city")
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations", SnapshotIDs: []string{ids["girona"], ids["mataro"]}}, "conflicting_city")
	expectPlanBlock(t, root, PlanRequest{Datasets: []string{"pack:girona:xema-stations", "pack:lleida:xema-stations"}}, "conflicting_city")
	expectPlanBlock(t, root, PlanRequest{City: "unknown", Question: "weather stations"}, "unknown_city")
	expectPlanBlock(t, root, PlanRequest{Question: "noise in Girona in April 2025"}, "unrecognized_terms")
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations in Girona", District: "01"}, "pack_scope")
}

func TestPlanCityEditionsAndMap(t *testing.T) {
	root := t.TempDir()
	schools := map[string][]string{"en": {"schools"}, "es": {"centros educativos"}, "ca": {"centres educatius"}}
	first := cityTable(t, root, "girona", "schools", "2024", schools)
	second := cityTable(t, root, "girona", "schools", "2026", schools)
	cityTable(t, root, "tarragona", "schools", "2024", schools)
	cityTable(t, root, "girona", "xema-stations", "", map[string][]string{"en": {"weather stations"}})
	expectPlanBlock(t, root, PlanRequest{Question: "schools in Girona"}, "period_required")
	expectPlanBlock(t, root, PlanRequest{Question: "map schools in Girona"}, "period_required")
	expectPlanBlock(t, root, PlanRequest{Question: "schools in Girona 2025"}, "outside_coverage")
	expectPlanBlock(t, root, PlanRequest{Question: "schools in Girona 2024", Radius: 500}, "center_required")
	expectPlanBlock(t, root, PlanRequest{Question: "schools in Girona 2024", SnapshotIDs: []string{second}}, "incompatible_snapshot")
	expectPlanBlock(t, root, PlanRequest{Question: "schools and weather stations in Girona 2024"}, "pack_scope")
	expectPlanBlock(t, root, PlanRequest{Question: "weather stations in Girona", Grain: "hour"}, "pack_scope")
	p, err := PlanQuery(root, PlanRequest{Question: "centres educatius de Girona 2026", Language: "ca"})
	if err != nil || p.Status != "ready" || p.DataArguments == nil || p.DataArguments.SnapshotID != second || p.DataArguments.Filter != "" || p.Sources[0].Edition != "2026" {
		t.Fatalf("%+v %v", p, err)
	}
	planner := Tools[slices.IndexFunc(Tools, func(t Tool) bool { return t.Name == "plan_query" })]
	schema, err := planner.Output.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []PlanRequest{
		{Question: "map schools in Girona 2024"},
		{Question: "mapa de centros educativos en Girona 2024", Language: "es"},
		{Question: "карта школ в Жироне 2024", Language: "ru"},
		{Question: "schools in Girona 2024", Grain: "snapshot"},
		{Question: "schools in Girona", Grain: "snapshot", SnapshotIDs: []string{first}},
		{Question: "schools in Girona 2024", Lat: 41.98, Lon: 2.82, Radius: 200},
		{Question: "schools near Centre Mar in Girona 2024", Radius: 200},
	} {
		request, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		response, err := planner.Run(root, request)
		if err != nil {
			t.Fatal(err)
		}
		p := response.(PlanResult)
		encoded, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var actual any
		if err = json.Unmarshal(encoded, &actual); err != nil {
			t.Fatal(err)
		}
		if err = schema.Validate(actual); err != nil {
			t.Fatalf("%+v output: %v", q, err)
		}
		if p.Status != "ready" || p.Tool != "get_geojson" || p.MapArguments == nil || p.MapArguments.SnapshotID != first || p.Arguments != nil || p.DataArguments != nil || p.WeatherArguments != nil {
			t.Fatalf("q=%+v plan=%+v", q, p)
		}
		params, _ := json.Marshal(p.MapArguments)
		i := slices.IndexFunc(Tools, func(t Tool) bool { return t.Name == "get_geojson" })
		result, err := Tools[i].Run(root, params)
		if err != nil {
			t.Fatal(err)
		}
		expected := 2
		if q.Radius > 0 {
			expected = 1
		}
		if result.(places.Collection).Matched != expected {
			t.Fatalf("unexpected map: %+v", result)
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

// Exercise each installed city profile by name, then execute the emitted
// arguments through the registered tool and check the source identity.
func TestPlanCatalonia(t *testing.T) {
	root := os.Getenv("CIVIC_CATALONIA_STORE")
	if root == "" {
		t.Skip("set CIVIC_CATALONIA_STORE to a local store of pinned Catalan city editions")
	}
	local, err := snapshot.List(root)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	var cities []string
	for _, s := range local {
		m := s.Source
		pr := m.Profile
		if pr == nil || pr.City == "barcelona" {
			continue
		}
		topic := strings.TrimPrefix(m.DatasetID, "pack:"+pr.City+":")
		city := strings.ReplaceAll(pr.City, "-", " ")
		var question, tool string
		switch topic {
		case "schools":
			question, tool = "map schools in "+city+" "+pr.Edition, "get_geojson"
		case "air":
			question, tool = "air quality in "+city+" "+m.DeclaredMonth, "query_data"
		case "xema-stations":
			question, tool = "weather stations in "+city, "query_data"
		case "xema":
			question, tool = "weather in "+city+" "+m.DeclaredMonth, "get_weather_coverage"
		default:
			continue
		}
		seen[topic]++
		if !slices.Contains(cities, pr.City) {
			cities = append(cities, pr.City)
		}
		t.Run(m.Input.File, func(t *testing.T) {
			p, err := PlanQuery(root, PlanRequest{Question: question})
			if err != nil || p.Status != "ready" || p.Tool != tool || len(p.Sources) != 1 || p.Sources[0].City != pr.City || p.Sources[0].SnapshotID != s.ID || p.Sources[0].Synthetic {
				t.Fatalf("%s: %+v %v", question, p, err)
			}
			input := map[string]any{"get_geojson": p.MapArguments, "query_data": p.DataArguments, "get_weather_coverage": p.WeatherArguments}[p.Tool]
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			index := slices.IndexFunc(Tools, func(t Tool) bool { return t.Name == p.Tool })
			if index < 0 {
				t.Fatal("missing tool", p.Tool)
			}
			result, err := Tools[index].Run(root, raw)
			if err != nil {
				t.Fatal(err)
			}
			switch v := result.(type) {
			case places.Collection:
				if v.SnapshotID != s.ID || p.Sources[0].Edition != pr.Edition || v.Matched+v.Unlocated != m.Counts.Rows || v.Matched == 0 {
					t.Fatalf("bad school map %d/%d", v.Matched, m.Counts.Rows)
				}
			case DataPage:
				if v.DatasetID != m.DatasetID || v.Request.SnapshotID != s.ID || v.Matched != m.Counts.Rows || v.Matched == 0 {
					t.Fatalf("bad page %d/%d", v.Matched, m.Counts.Rows)
				}
				if topic == "air" && (!v.Request.Prefix || v.Request.Equals == nil || *v.Request.Equals != m.DeclaredMonth || v.Request.Filter != pr.Date) {
					t.Fatal(v.Request)
				}
			case WeatherCoverage:
				if v.Request.SnapshotID != s.ID || v.Hours == 0 || len(v.Stations) != len(pr.Stations) {
					t.Fatal(v.Request)
				}
				for _, station := range v.Stations {
					if !slices.Contains(pr.Stations, station.Station) || station.Complete+station.Incomplete != v.Hours {
						t.Fatal(station)
					}
				}
			default:
				t.Fatalf("unexpected result %T", result)
			}
		})
	}
	if len(seen) != 4 || len(cities) < 2 {
		t.Fatalf("expected a multi-city store with the four Catalonia profiles, got %v", seen)
	}
	t.Logf("Planned and executed %v in %d cities", seen, len(cities))
	expectPlanBlock(t, root, PlanRequest{Question: "schools 2024"}, "ambiguous_dataset")
}

func TestMixedWeatherNeedsCity(t *testing.T) {
	root := os.Getenv("CIVIC_MIXED_STORE")
	if root == "" {
		t.Skip("set CIVIC_MIXED_STORE to the reviewed Barcelona and Catalonia releases")
	}
	expectPlanBlock(t, root, PlanRequest{Question: "XEMA 2025-04"}, "ambiguous_dataset")
	for _, test := range []struct{ city, station, tool string }{{"barcelona", "D5", "join_sources"}, {"girona", "", "get_weather_coverage"}} {
		p, err := PlanQuery(root, PlanRequest{Question: "XEMA 2025-04", City: test.city, Station: test.station})
		if err != nil || p.Status != "ready" || p.Tool != test.tool {
			t.Fatalf("city %s: %v %v", test.city, p, err)
		}
	}
}
