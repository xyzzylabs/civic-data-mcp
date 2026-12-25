package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLocalPackStdio(t *testing.T) {
	bin, dir, store := binaries(t), t.TempDir(), t.TempDir()
	pack := filepath.Join("..", "examples", "packs", "local-pack.json")
	check(t, exec.CommandContext(t.Context(), "sh", filepath.Join("..", "examples", "packs", "fixture.sh"), dir).Run())
	install := func(key, file string) string {
		t.Helper()
		got := cli(t, bin, store, nil, "-pack", pack, "import_pack", "-key", key, "-archive", filepath.Join(dir, file))
		return got["snapshot_id"].(string)
	}
	stations := install("stations", "stations.csv")
	areas := install("areas", "areas.geojson")
	values := install("readings", "readings.json")
	query := object{
		"left":  object{"snapshot_id": stations, "columns": []string{"code"}},
		"right": object{"snapshot_id": areas, "columns": []string{"area"}},
		"grain": "day", "timezone": "UTC", "spatial_predicate": "within", "require_complete": true,
	}
	var joined object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		lookup := call("search_datasets", object{"query": "пример станций", "language": "ru"})
		if lookup["total"] != 1.0 {
			t.Fatal(lookup)
		}
		r := call("query_data", object{"snapshot_id": values, "columns": []string{"code", "value"}})
		if !reflect.DeepEqual(r["rows"], []any{[]any{"01", "0"}, []any{"02", ""}}) {
			t.Fatal(r)
		}
		profile := call("profile_portal", object{"snapshot_id": areas})
		if profile["space"].(object)["selected"].(object)["kind"] != "polygon" || profile["scope"].(object)["pack"].(object)["snapshot_id"] != areas {
			t.Fatal(profile)
		}
		joined = call("join_portals", query)
		if joined["total_pairs"] != 1.0 || joined["matches"].([]any)[0].(object)["left_values"].(object)["code"] != "01" {
			t.Fatal(joined)
		}
		match := func(id string) object { return object{"snapshot_id": id, "match_fields": []string{"code"}} }
		keys := call("join_portals", object{"left": match(stations), "right": match(values), "grain": "day"})
		if keys["total_pairs"] != 2.0 {
			t.Fatal(keys)
		}
	})
	archive := filepath.Join(dir, "joined.zip")
	receipt := cli(t, bin, store, query, "export_replay", "-tool", "join_portals", "-out", archive)
	restored := filepath.Join(dir, "restored")
	verify := cli(t, bin, restored, nil, "import_replay", "-archive", archive, "-sha256", receipt["archive_sha256"].(string))
	if !reflect.DeepEqual(receipt, verify) || !reflect.DeepEqual(joined, cli(t, bin, restored, query, "join_portals")) {
		t.Fatal("pack replay changed")
	}
}

func TestCounterPackRealStdio(t *testing.T) {
	path := os.Getenv("CIVIC_COUNTERS_2024")
	if path == "" {
		t.Skip("set CIVIC_COUNTERS_2024 to the verified 2024 counter directory CSV")
	}
	data, err := os.ReadFile(path)
	check(t, err)
	bin, dir, store := binaries(t), t.TempDir(), t.TempDir()
	local := filepath.Join(dir, "counters-2024.csv")
	check(t, os.WriteFile(local, data, 0600))
	result := cli(t, bin, store, nil, "-pack", filepath.Join("..", "examples", "counter-directory.json"), "import_pack", "-key", "counters-2024", "-archive", local)
	args := object{"snapshot_id": result["snapshot_id"]}
	compareStdio(t, bin, store, func(call func(string, object) object) {
		p := call("profile_portal", args)
		count := p["space"].(object)["selected"].(object)["valid_rows"].(float64)
		features := call("get_geojson", args)
		if count <= 0 || count != features["matched"] {
			t.Fatal(count, features["matched"])
		}
		pairs := call("join_portals", object{"left": args, "right": args, "unique_pairs": true, "pair_radius_m": 500, "limit": 1})
		if pairs["total_pairs"].(float64) <= 0 {
			t.Fatal(pairs)
		}
		t.Logf("%v mapped counter locations, %v distinct pairs at most 500 m apart", count, pairs["total_pairs"])
	})
}
