package integration_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// These are monthly profile keys with day classes, including cells without a
// measurement. Only the annual inventory supplies coordinates. Neither input
// describes an observation at an individual date or hour.
func TestScaleGaugeGeotimeStdio(t *testing.T) {
	root := os.Getenv("CIVIC_GAUGE_STORE")
	if root == "" {
		t.Skip("set CIVIC_GAUGE_STORE to the pinned 2024 Barcelona gauge store")
	}
	var pins struct {
		AccessDate string `json:"access_date"`
		Inputs     []struct{ File, URL, SHA256 string }
	}
	var ids object
	readPortalFixture(t, "../examples/gauges/inputs.json", &pins)
	readPortalFixture(t, "../examples/gauges/april-2024.json", &ids)
	if len(pins.Inputs) != 2 || pins.Inputs[0].File != "2024_aforament_descripcio.csv" || pins.Inputs[1].File != "2024_aforament_detall_valor.csv" {
		t.Fatal("expected the 2024 inventory and day-type profiles")
	}
	digest := func(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
	source := func(i int, key string) [][]string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, "gauges", ids[key].(string), "source.csv"))
		check(t, err)
		if digest(raw) != pins.Inputs[i].SHA256 {
			t.Fatalf("%s source digest mismatch", key)
		}
		rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
		check(t, err)
		return rows[1:]
	}

	type point struct{ lat, lon float64 }
	type site struct {
		p        point
		lat, lon string
	}
	sites := map[string]site{}
	positions := map[point]bool{}
	inventory := [][]string{{"site_id", "lat", "lon", "year"}}
	for _, row := range source(0, "inventory_snapshot_id") {
		id := strings.TrimSpace(row[0])
		lat, err := strconv.ParseFloat(row[10], 64)
		check(t, err)
		lon, err := strconv.ParseFloat(row[9], 64)
		check(t, err)
		if _, exists := sites[id]; exists || id == "" || !(lat >= 41.30 && lat <= 41.48 && lon >= 2.05 && lon <= 2.25) {
			t.Fatalf("invalid or duplicate gauge %q", id)
		}
		p := point{lat, lon}
		sites[id] = site{p, row[10], row[9]}
		positions[p] = true
		inventory = append(inventory, []string{id, row[10], row[9], "2024"})
	}
	if len(positions) >= len(sites) {
		t.Fatal("expected distinct IDs at shared positions")
	}
	// Independent exhaustive reference over IDs, preserving co-locations.
	const radius, rad = 25, math.Pi / 180
	neighbors := map[string]int{}
	pairs := map[[2]point]bool{}
	for id, a := range sites {
		for _, b := range sites {
			x := (a.p.lon - b.p.lon) * math.Cos((a.p.lat+b.p.lat)*rad/2)
			if 6371000*rad*math.Hypot(x, a.p.lat-b.p.lat) <= radius {
				neighbors[id]++
				pairs[[2]point{a.p, b.p}] = true
			}
		}
	}
	type cell struct {
		id           string
		month, class int
	}
	seen := map[cell]bool{}
	profiles := [][]string{{"site_id", "lat", "lon", "year", "month", "day_class"}}
	total := 0
	for _, row := range source(1, "profile_snapshot_id") {
		id := strings.TrimSpace(row[1])
		month, err := strconv.Atoi(row[2])
		check(t, err)
		class, err := strconv.Atoi(row[3])
		check(t, err)
		s, ok := sites[id]
		k := cell{id, month, class}
		if !ok || row[0] != "2024" || month < 1 || month > 12 || class < 1 || class > 5 || seen[k] {
			t.Fatalf("unmatched, invalid or duplicate profile %+v", k)
		}
		seen[k] = true
		total += neighbors[id]
		profiles = append(profiles, []string{id, s.lat, s.lon, row[0], row[2], row[3]})
	}
	if len(seen) != len(sites)*12*5 {
		t.Fatalf("incomplete profile grid: %d cells", len(seen))
	}

	bin, store := binaries(t), t.TempDir()
	install := func(i int, name string, rows [][]string) any {
		t.Helper()
		var buf bytes.Buffer
		check(t, csv.NewWriter(&buf).WriteAll(rows))
		path := filepath.Join(t.TempDir(), name+".csv")
		check(t, os.WriteFile(path, buf.Bytes(), 0600))
		pin := object{"dataset_id": name, "format": "csv", "url": pins.Inputs[i].URL + "#" + name, "access_date": pins.AccessDate, "sha256": digest(buf.Bytes())}
		return cli(t, bin, store, pin, "import_table", "-archive", path)["table_id"]
	}
	right := install(0, "derived-gauge-inventory", inventory)
	left := install(1, "derived-gauge-profile-keys", profiles)
	asParquet := func(id any, count int) any {
		t.Helper()
		path := filepath.Join(t.TempDir(), "derived.parquet")
		out := cli(t, bin, store, object{"table_id": id}, "export_parquet", "-out", path)
		raw, err := os.ReadFile(path)
		check(t, err)
		pin := out["derived_pin"].(object)
		if digest(raw) != out["sha256"] || out["sha256"] != pin["sha256"] || pin["format"] != "parquet" || out["rows"] != float64(count) {
			t.Fatalf("unexpected derived table receipt: %v", out)
		}
		t.Logf("%d rows: %.0f CSV bytes to %d Parquet bytes", count, out["source"].(object)["bytes"], len(raw))
		return cli(t, bin, store, pin, "import_table", "-archive", path)["table_id"]
	}
	previews := map[string]any{}
	run := func(format string, left, right any) {
		compareStdio(t, bin, store, func(call func(string, object) object) {
			a := object{"table_id": left, "time_fields": []string{"year", "month"}, "space_fields": []string{"lat", "lon"}, "columns": []string{"site_id", "month", "day_class"}}
			b := object{"table_id": right, "time_fields": []string{"year"}, "space_fields": []string{"lat", "lon"}, "columns": []string{"site_id"}}
			q := object{"stream_left": true, "left": a, "right": b, "grain": "year", "pair_radius_m": radius, "require_complete": true, "limit": 2}
			verify := func(n, distinct int, cardinality string) {
				t.Helper()
				r := call("join_portals", q)
				m := call("check_compatibility", q)
				if r["total_pairs"] != float64(n) || r["distinct_point_pairs"] != float64(distinct) ||
					r["matched_buckets"] != 1.0 || r["left"].(object)["time"].(object)["kind"] != "month" ||
					r["right"].(object)["time"].(object)["kind"] != "year" || r["execution"].(object)["strategy"] != "stream_hash_rtree" ||
					len(r["matches"].([]any)) != 2 || r["matches"].([]any)[0].(object)["bucket"] != "2024" {
					t.Fatalf("unexpected spatial or temporal coverage: %v", r)
				}
				if m["status"] != "matched" || m["cardinality"] != cardinality || m["partial"] != false ||
					m["total_pairs"] != r["total_pairs"] || m["join_result_sha256"] != r["result_sha256"] ||
					m["left"].(object)["matched_rows"] != float64(len(seen)) || m["right"].(object)["matched_rows"] != float64(len(sites)) {
					t.Fatalf("unexpected compatibility: %v", m)
				}
				if format == "csv" {
					previews[cardinality] = r["matches"]
				} else if !reflect.DeepEqual(previews[cardinality], r["matches"]) {
					t.Fatalf("%s: Parquet and CSV match previews differ", cardinality)
				}
				t.Log(format, cardinality, n, distinct, r["execution"], r["result_sha256"])
			}
			verify(total, len(pairs), "many_to_many")
			a["match_fields"], b["match_fields"] = []string{"site_id"}, []string{"site_id"}
			verify(len(seen), len(positions), "many_to_one")
			q["grain"] = "month"
			if m := call("check_compatibility", q); m["status"] != "insufficient_precision" || m["total_pairs"] != nil {
				t.Fatalf("annual inventory cannot resolve profile months: %v", m)
			}
		})
	}
	run("csv", left, right)
	run("parquet", asParquet(left, len(seen)), asParquet(right, len(sites)))
}
