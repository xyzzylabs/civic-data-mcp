package integration_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func joinFixture(t *testing.T, bin, store, name, body, month string) string {
	t.Helper()
	dir := t.TempDir()
	path, manifest := filepath.Join(dir, name), filepath.Join(dir, "inputs.json")
	check(t, os.WriteFile(path, []byte(body), 0600))
	pin := object{"synthetic": true, "file": name, "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
	b, err := json.Marshal(object{"access_date": "2026-01-01", "inputs": []object{pin}})
	check(t, err)
	check(t, os.WriteFile(manifest, b, 0600))
	args := []string{"import", "-archive", path, "-manifest", manifest}
	if month != "" {
		args = append(args, "-month", month)
	}
	result := cli(t, bin, store, nil, args...)
	check(t, os.Remove(path))
	return result["snapshot_id"].(string)
}

func verifyJoinReceipt(t *testing.T, bin, store string, result object) {
	t.Helper()
	// Replay in a new process. Verify the page and every reference edition.
	compareStdio(t, bin, store, func(call func(string, object) object) {
		id := result["evidence_id"].(string)
		r := call("get_evidence", object{"evidence_id": id})
		sources := []any{r["snapshot_id"]}
		additional, _ := r["additional_sources"].([]any)
		for _, s := range additional {
			sources = append(sources, s.(object)["snapshot_id"])
		}
		if id == "" || r["evidence_id"] != id || !reflect.DeepEqual(r["join"], result) || !reflect.DeepEqual(sources, result["request"].(object)["snapshot_ids"]) {
			t.Fatal("join result or provenance changed after restart")
		}
	})
}

func TestJoinStdio(t *testing.T) {
	bin, store := binaries(t), t.TempDir()
	// Both ends of segment 10 are outside the circle, but the line crosses it.
	roads := joinFixture(t, bin, store, "transit_relacio_trams.csv", `Tram,Descripció,Coordenades
10,Crossing,"2.16,41.387,2.18,41.387"
20,Outside,"2.16,41.397,2.18,41.397"
`, "")
	traffic := joinFixture(t, bin, store, "2024_04_Abril_TRAMS_TRAMS.csv", `idTram,data,estatActual,estatPrevist
10,20240401000500,0,1
10,20240401001500,3,5
20,20240401002000,6,6
30,20240401010500,4,0
10,20240401020000,1,1
`, "2024-04")
	energy := joinFixture(t, bin, store, "2024_consum_electricitat_bcn.csv", `Any,Data,Codi_Postal,Sector_Economic,Tram_Horari,Valor
2024,2024-04-01,08001,Test,No consta,42
2024,2024-04-01,08002,Test,No consta,99
`, "")
	q := object{
		"snapshot_ids": []string{traffic, roads, energy}, "lat": 41.387, "lon": 2.17, "radius_m": 500,
		"include_context": true, "where": []object{{"layer": 2, "column": "Codi_Postal", "equals": "08001"}},
		"grain": "hour", "road_clock": "Europe/Madrid", "timezone": "Europe/Madrid", "limit": 1,
		"start": "2024-04-01T00:00:00+02:00", "end": "2024-04-01T02:00:00+02:00",
	}
	var first, last object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		first = call("join_sources", q)
		layers := first["layers"].([]any)
		a := layers[0].(object)
		cells := spatialHour(t, first)["cells"].([]any)
		if first["buckets"] != 2.0 || first["joint_buckets"] != 1.0 || first["next_cursor"] == "" ||
			a["window"].(object)["records"] != 2.0 || a["unmatched_key"] != 1.0 || a["outside_area"] != 1.0 || a["outside_window"] != 1.0 ||
			layers[1].(object)["window"].(object)["records"] != 1.0 || cells[0].(object)["records"] != 2.0 || cells[1] != nil {
			t.Fatalf("unexpected join page: %v", first)
		}
		// Electricity stays at its daily resolution, with an explicit
		// postal filter. A radius alone could not select a postal code.
		power := layers[2].(object)
		context := power["coarser_intervals"].([]any)
		if cells[2] != nil || power["scope"] != "time_only" || power["filtered"] != 1.0 ||
			len(context) != 1 || context[0].(object)["value"].(object)["metrics"].(object)["published_value_sum"] != 42.0 {
			t.Fatal("unexpected hourly disaggregation, area or postal filter")
		}
		q["cursor"] = first["next_cursor"]
		last = call("join_sources", q)
		row := spatialHour(t, last)
		if row["start"] != "2024-04-01T01:00:00+02:00" || row["cells"].([]any)[0].(object)["records"] != 0.0 ||
			last["next_cursor"] != "" || last["evidence_id"] == first["evidence_id"] || !reflect.DeepEqual(last["layers"], layers) {
			t.Fatalf("unexpected continuation: %v", last)
		}
	})
	verifyJoinReceipt(t, bin, store, first)
	verifyJoinReceipt(t, bin, store, last)
}

func TestJoinReferenceStdio(t *testing.T) {
	path := os.Getenv("CIVIC_INVENTORY")
	if path == "" {
		t.Skip("set CIVIC_INVENTORY and CIVIC_STORE to exercise the installed collection")
	}
	store := os.Getenv("CIVIC_STORE")
	if store == "" {
		t.Fatal("CIVIC_STORE is required")
	}
	b, err := os.ReadFile(path)
	check(t, err)
	var inventory []object
	check(t, json.Unmarshal(b, &inventory))
	bin := binaries(t)
	find := func(file, month, transform string) string {
		t.Helper()
		for _, entry := range inventory {
			s := entry["source"].(object)
			if s["input"].(object)["file"] == file && s["declared_month"] == month && s["transform"] == transform {
				return entry["snapshot_id"].(string)
			}
		}
		t.Fatalf("missing installed edition %s for %s", file, month)
		return ""
	}
	table := func(file, month string) string { return find(file, month, "source-table/v1") }
	query := func(year, grain string, ids ...string) object {
		return object{"snapshot_ids": ids, "timezone": "Europe/Madrid", "grain": grain,
			"start": year + "-04-01T00:00:00+02:00", "end": year + "-05-01T00:00:00+02:00"}
	}
	run := func(t *testing.T, q object, expectedJoint int, want ...int) object {
		t.Helper()
		var result object
		compareStdio(t, bin, store, func(call func(string, object) object) { result = call("join_sources", q) })
		layers := result["layers"].([]any)
		if len(layers) != len(want) || result["joint_buckets"] != float64(expectedJoint) {
			t.Fatalf("unexpected layer or bucket count: %d layers, %v joint buckets", len(layers), result["joint_buckets"])
		}
		for i, n := range want {
			if n < 0 {
				continue
			}
			if got := layers[i].(object)["window"].(object)["records"]; got != float64(n) {
				t.Fatalf("layer %d has %v records, want %d", i, got, n)
			}
		}
		verifyJoinReceipt(t, bin, store, result)
		return result
	}
	t.Run("road_network", func(t *testing.T) {
		q := query("2024", "hour", table("2024_04_Abril_TRAMS_TRAMS.csv", "2024-04"), table("transit_relacio_trams.csv", ""), table("2024_04_Abril_ITINERARIS_ITINERARIS.csv", "2024-04"))
		q["lat"], q["lon"], q["radius_m"] = 41.387, 2.17, 500
		q["include_context"], q["road_clock"] = true, "Europe/Madrid"
		// The itinerary table has its own ID namespace. It contributes time
		// context without being clipped to a same-numbered road segment.
		v := run(t, q, 581, 67746, 21, 252564)
		layers := v["layers"].([]any)
		if v["buckets"] != 720.0 || layers[0].(object)["unmatched_key"] != 16130.0 || layers[2].(object)["scope"] != "time_only" {
			t.Fatal("unexpected road coverage or unmatched segment count")
		}
	})
	for _, tc := range []struct {
		year, energy     string
		days, air, power int
	}{
		{"2024", "2024_consum_electricitat_bcn.csv", 30, 1920, 18810},
		{"2025", "2025_consum_electricitat_BCN.csv", 29, 2030, 18755},
	} {
		t.Run("daily_"+tc.year, func(t *testing.T) {
			q := query(tc.year, "day", table(tc.year+"_04_Abril_qualitat_aire_BCN.csv", tc.year+"-04"), table(tc.energy, ""))
			v := run(t, q, tc.days, tc.air, tc.power)
			if v["buckets"] != 30.0 {
				t.Fatal("missing days must remain in the output")
			}
		})
	}
	t.Run("networks_and_listings", func(t *testing.T) {
		const month = "2025-04"
		q := query("2025", "day", table("culture_locations.json", month),
			find("2025_04Abr_XarxaSoroll_EqMonitor_Dades_1Min.zip", month, "hour-laeq/v1"),
			find("XarxaSoroll_EquipsMonitor_Soroll.csv", month, "noise-equipment/v1"),
			find("2025_04_Abril_BicingNou_ESTACIONS.7z", month, "bicing-status/v1"),
			find("2025_04_Abril_BicingNou_INFORMACIO.7z", month, "bicing-locations/v1"))
		q["lat"], q["lon"], q["radius_m"] = 41.387, 2.17, 500
		v := run(t, q, 30, 60, -1, -1, -1, -1)
		cells := v["rows"].([]any)[0].(object)["cells"].([]any)
		if cells[0].(object)["records"] != 4.0 || cells[1].(object)["records"] == 0.0 || cells[3].(object)["records"] == 0.0 {
			t.Fatal("wrong April 1 location or report count")
		}
	})
}

// TestJoinCasesStdio can replay a private directory of operator-selected
// queries without shipping any archive, source ID or location in the test.
func TestJoinCasesStdio(t *testing.T) {
	dir := os.Getenv("CIVIC_JOIN_CASES")
	if dir == "" {
		t.Skip("set CIVIC_JOIN_CASES to exercise additional private requests")
	}
	store := os.Getenv("CIVIC_STORE")
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	check(t, err)
	if len(files) == 0 || store == "" {
		t.Fatal("expected query files and a local store")
	}
	bin := binaries(t)
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			raw, err := os.ReadFile(file)
			check(t, err)
			var q object
			check(t, json.Unmarshal(raw, &q))
			var result object
			compareStdio(t, bin, store, func(call func(string, object) object) { result = call("join_sources", q) })
			verifyJoinReceipt(t, bin, store, result)
		})
	}
}
