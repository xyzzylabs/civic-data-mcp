package integration_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCataloniaDirectoryStdio(t *testing.T) {
	b, root := binaries(t), t.TempDir()
	compareStdio(t, b, root, func(call func(string, object) object) {
		cities := call("list_cities", object{})
		entries := cities["cities"].([]any)
		if cities["default_city"] != "barcelona" || len(entries) != 15 {
			t.Fatal(cities)
		}
		for _, e := range entries {
			p := e.(object)
			if p["pinned_sources_installed"] != 0.0 {
				t.Fatal("empty store")
			}
			key := p["city"].(string)
			inv := call("discover_sources", object{"city": p["name"]})
			if inv["city"] != key || inv["total"] != p["sources"] {
				t.Fatal(p, inv)
			}
		}
		g := call("discover_sources", object{"city": "Gerona", "query": "escoles", "edition_year": "2024"})
		if g["total"] != 1.0 || g["matches"].([]any)[0].(object)["source_key"] != "girona-schools-2024" {
			t.Fatal(g)
		}
	})
	cfg := filepath.Join("..", "internal", "packs", "catalonia", "olot.json")
	custom := cli(t, b, root, object{}, "-pack", cfg, "list_cities")
	if len(custom["cities"].([]any)) != 1 || custom["default_city"] != "olot" {
		t.Fatal(custom)
	}
}

func TestCataloniaMixedStdio(t *testing.T) {
	store := os.Getenv("CIVIC_MIXED_STORE")
	if store == "" {
		t.Skip("set CIVIC_MIXED_STORE to the audited Barcelona and Catalonia releases")
	}
	bin := binaries(t)
	var lookup, receipt object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		inventory := call("list_cities", object{})
		for _, e := range inventory["cities"].([]any) {
			p := e.(object)
			if p["sources"] != p["pinned_sources_installed"] {
				t.Fatal(p)
			}
		}
		lookupID := func(city, year string) string {
			t.Helper()
			result := call("search_datasets", object{"city": city, "edition_year": year, "query": "centros educativos", "language": "es"})
			if result["total"] != 1.0 {
				t.Fatal(result)
			}
			m := result["matches"].([]any)[0].(object)
			edition := m["editions"].([]any)[0].(object)
			if m["edition_count"] != 1.0 || edition["edition_year"] != year {
				t.Fatal(m)
			}
			return edition["snapshot_id"].(string)
		}
		before, after := lookupID("Badalona", "2024"), lookupID("Badalona", "2026")
		diff := call("diff_versions", object{"before_snapshot_id": before, "after_snapshot_id": after})
		if diff["mode"] != "keyed" || diff["relationship"] != "different_editions" {
			t.Fatal(diff)
		}
		place := call("resolve_place", object{"city": "badalona", "year": "2024", "query": "Cultural"})
		if place["status"] != "ambiguous" || place["total"] != 2.0 {
			t.Fatal(place)
		}
		schools := call("plan_query", object{"question": "карта школ в Жироне 2024"})
		if schools["tool"] != "get_geojson" {
			t.Fatal(schools)
		}
		page := call("get_geojson", schools["map_arguments"].(object))
		if page["city"] != "girona" || page["matched"] != 84.0 {
			t.Fatal("unexpected city or point count")
		}
		search := call("search_datasets", object{"query": "schools", "language": "en", "limit": 5})
		if search["total"] != 14.0 || search["ambiguous"] != true || search["next_cursor"] == "" {
			t.Fatal("missing city ambiguity or pagination")
		}
		air := call("plan_query", object{"question": "air quality in Tarragona April 2025"})
		if air["tool"] != "query_data" {
			t.Fatal(air)
		}
		page = call("query_data", air["data_arguments"].(object))
		if page["matched_rows"] != 750.0 {
			t.Fatal("unexpected XVPCA station-day-pollutant count")
		}
		plan := call("plan_query", object{"question": "weather in Lleida April 2025"})
		if plan["tool"] != "get_weather_coverage" {
			t.Fatal(plan)
		}
		weather := call("get_weather_coverage", plan["weather_arguments"].(object))
		slots := weather["stations"].([]any)
		if len(slots) != 2 || weather["hours"] != 720.0 {
			t.Fatal(weather)
		}
		for i, s := range slots {
			c := s.(object)
			if c["weather_station"] != []string{"VK", "YJ"}[i] || c["complete_hours"] != 48.0 {
				t.Fatal(c)
			}
		}
		lookup = object{"evidence_id": weather["evidence_id"]}
		receipt = call("get_evidence", lookup)
		for _, q := range []object{
			{"city": "girona", "question": "Bicing April 2025"},
			{"city": "mataro", "question": "XEMA April 2025"},
			{"question": "schools in Girona and Badalona 2024"},
		} {
			if got := call("plan_query", q); got["status"] != "blocked" {
				t.Fatal(got)
			}
		}
		if got := call("plan_query", object{"question": "Bicing and noise April 2025", "place": "Eixample"}); got["tool"] != "join_sources" {
			t.Fatal(got)
		}
	})
	path := filepath.Join(t.TempDir(), "weather.zip")
	expected := cli(t, bin, store, lookup, "export_evidence", "-out", path)
	target := filepath.Join(t.TempDir(), "replay")
	if got := cli(t, bin, target, nil, "import_evidence", "-archive", path); !reflect.DeepEqual(got, expected) {
		t.Fatal("weather bundle changed")
	}
	compareStdio(t, bin, target, func(call func(string, object) object) {
		if !reflect.DeepEqual(call("get_evidence", lookup), receipt) {
			t.Fatal("weather receipt changed")
		}
	})
}
