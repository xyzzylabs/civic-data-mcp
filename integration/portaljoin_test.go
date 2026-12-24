package integration_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func readPortalFixture(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(path)
	check(t, err)
	check(t, json.Unmarshal(data, dst))
}

// The saved projections cover seven publishers. Validation is offline even
// for publishers whose original response included more fields than requested.
func TestPortalJoinReal(t *testing.T) {
	dir := os.Getenv("CIVIC_JOIN_PORTAL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_JOIN_PORTAL_AUDIT to the directory containing pages and store")
	}
	compareStdio(t, binaries(t), filepath.Join(dir, "store"), func(call func(string, object) object) {
		ids := map[string]string{}
		input := func(names ...string) object {
			var captures []string
			for _, name := range names {
				captures = append(captures, ids[name])
			}
			return object{"capture_ids": captures}
		}
		for _, tc := range []struct {
			name, clock string
			rows        int
			complete    bool
		}{
			{"barcelona", "no_usable_values", 20, false},
			{"barcelona-dated", "day", 8, false},
			{"generalitat", "day", 15, false},
			{"generalitat-next", "day", 15, false},
			{"generalitat-dated", "day", 20, false},
			{"generalitat-girona", "day", 5, false},
			{"generalitat-hospitalet", "day", 5, true},
			{"girona", "unavailable", 6, false},
			{"girona-next", "unavailable", 6, false},
			{"aoc", "explicit_required", 8, false},
			{"reus", "unavailable", 7, true},
			{"diba", "unavailable", 1, true},
			{"idescat", "year", 3, true},
		} {
			var page struct {
				ID string `json:"capture_id"`
			}
			readPortalFixture(t, filepath.Join(dir, "pages", tc.name+".json"), &page)
			ids[tc.name] = page.ID
			profile := call("profile_portal", input(tc.name))
			scope := profile["scope"].(object)
			if scope["rows"] != float64(tc.rows) || scope["complete_query"] != tc.complete {
				t.Fatalf("%s scope: %v", tc.name, scope)
			}
			space, clock := profile["space"].(object), profile["time"].(object)
			if tc.name == "idescat" {
				if space["status"] != "unavailable" {
					t.Fatalf("Idescat cells acquired coordinates: %v", space)
				}
			} else if space["status"] != "automatic" || space["selected"].(object)["valid_rows"] != float64(tc.rows) {
				t.Fatalf("%s space: %v", tc.name, space)
			}
			switch tc.clock {
			case "day", "year":
				if clock["status"] != "automatic" || clock["selected"].(object)["kind"] != tc.clock || clock["selected"].(object)["valid_rows"] != float64(tc.rows) {
					t.Fatalf("%s time: %v", tc.name, clock)
				}
			default:
				if clock["status"] != tc.clock || clock["selected"] != nil {
					t.Fatalf("%s time: %v", tc.name, clock)
				}
			}
			if tc.name == "barcelona" && clock["candidates"].([]any)[0].(object)["missing_rows"] != 20.0 {
				t.Fatalf("null planting dates: %v", clock)
			}
		}

		pairs := func(left, right, options object, want int) object {
			t.Helper()
			options["left"], options["right"] = left, right
			got := call("join_portals", options)
			if got["total_pairs"] != float64(want) || len(got["result_sha256"].(string)) != 64 {
				t.Fatalf("join %v: got %v pairs, want %d", options, got["total_pairs"], want)
			}
			return got
		}
		trees, air := input("barcelona-dated"), input("generalitat-dated")
		trees["columns"] = []string{"codi"}
		air["columns"] = []string{"codi_eoi", "contaminant"}
		// Four trees near one station with seven pollutant rows each.
		pairs(trees, air, object{"grain": "day"}, 160)
		pairs(trees, air, object{"grain": "day", "pair_radius_m": 2000}, 0)
		pairs(trees, air, object{"grain": "day", "pair_radius_m": 3000}, 41)
		got := pairs(trees, air, object{"grain": "day", "pair_radius_m": 2500, "limit": 10}, 28)
		matches := got["matches"].([]any)
		if len(matches) != 10 || got["distinct_point_pairs"] != 4.0 || got["matched_buckets"] != 1.0 {
			t.Fatalf("tree/air multiplicity: %v", got)
		}
		for _, item := range matches {
			m := item.(object)
			if m["bucket"] != "2026-12-02" || m["distance_m"].(float64) > 2500 || len(m["left_values"].(object)) != 1 || len(m["right_values"].(object)) != 2 {
				t.Fatalf("tree/air match: %v", m)
			}
		}
		pairs(input("generalitat"), input("generalitat-next"), object{"grain": "day", "pair_radius_m": 1}, 25)
		pairs(input("girona", "girona-next"), input("generalitat-girona"), object{"pair_radius_m": 500}, 10)
		pairs(input("aoc"), input("generalitat-hospitalet"), object{"pair_radius_m": 500}, 5)
		pairs(input("reus"), input("girona"), object{"pair_radius_m": 5000}, 0)
		pairs(input("diba"), input("idescat"), object{"same_municipality": true, "require_complete": true}, 3)
		town := input("diba")
		town["municipality_field"] = "ine"
		pairs(town, input("generalitat", "generalitat-next"), object{"same_municipality": true}, 30)
		pairs(input("generalitat"), input("idescat"), object{"same_municipality": true, "grain": "year"}, 45)
		pairs(air, input("idescat"), object{"same_municipality": true, "grain": "year"}, 0)
		pairs(input("generalitat-girona"), input("idescat"), object{"same_municipality": true, "grain": "year"}, 0)
	})
}

// Compare consecutive completed annual datasets, wrapping around once. The
// reference counts are intersections of the original grouped year labels.
// A missing year is ineligible. civic_count is never a pairing weight.
func TestPortalJoinAnnual(t *testing.T) {
	dir := os.Getenv("CIVIC_PORTAL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_PORTAL_AUDIT to the local public portal audit directory")
	}
	bin, store := binaries(t), filepath.Join(dir, "store")
	var summary struct {
		Datasets []struct {
			ID, Status string
			Groups     int
			Pages      []struct {
				Offset int
				ID     string `json:"capture_id"`
			}
		}
	}
	readPortalFixture(t, filepath.Join(dir, "reference", "summary.json"), &summary)
	type annual struct {
		id    string
		input object
		years map[string]bool
	}
	var series []annual
	for _, ds := range summary.Datasets {
		if ds.Status != "complete" {
			continue
		}
		years := map[string]bool{}
		var ids []string
		for _, p := range ds.Pages {
			name := ds.ID
			if p.Offset != 0 {
				name += fmt.Sprintf("-%d", p.Offset)
			}
			var page struct {
				ID   string `json:"capture_id"`
				Rows []struct{ Any string }
			}
			readPortalFixture(t, filepath.Join(dir, "annual", name+".json"), &page)
			if page.ID != p.ID {
				t.Fatalf("%s reference points to another capture", name)
			}
			ids = append(ids, p.ID)
			for _, r := range page.Rows {
				if r.Any != "" {
					years[r.Any] = true
				}
			}
		}
		input := object{"capture_ids": ids}
		profile := cli(t, bin, store, input, "profile_portal")
		scope, clock := profile["scope"].(object), profile["time"].(object)
		if scope["complete_query"] != true || scope["rows"] != float64(ds.Groups) || clock["status"] != "automatic" {
			t.Fatalf("%s incomplete annual profile: %v", ds.ID, profile)
		}
		key := clock["selected"].(object)
		if key["kind"] != "year" || key["valid_rows"] != float64(len(years)) || key["missing_rows"] != float64(ds.Groups-len(years)) || key["invalid_rows"] != 0.0 {
			t.Fatalf("%s year key: %v", ds.ID, key)
		}
		series = append(series, annual{ds.ID, input, years})
	}
	if len(series) != 107 {
		t.Fatalf("expected 107 complete annual datasets, got %d", len(series))
	}
	total := 0
	for i, left := range series {
		right := series[(i+1)%len(series)]
		want := 0
		for y := range left.years {
			if right.years[y] {
				want++
			}
		}
		got := cli(t, bin, store, object{"left": left.input, "right": right.input, "grain": "year", "require_complete": true, "limit": 1}, "join_portals")
		if got["total_pairs"] != float64(want) {
			t.Fatalf("%s × %s: got %v year pairs, want %d", left.id, right.id, got["total_pairs"], want)
		}
		total += want
	}
	t.Logf("%d complete annual joins, %d shared year pairs", len(series), total)
}

// Two XEMA half-hourly readings of sixteen variables at station X4.
// data_lectura is in Universal Time despite the absence of an offset.
func TestPortalJoinHourly(t *testing.T) {
	dir := os.Getenv("CIVIC_HOURLY_PORTAL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_HOURLY_PORTAL_AUDIT to the directory containing XEMA pages and store")
	}
	compareStdio(t, binaries(t), filepath.Join(dir, "store"), func(call func(string, object) object) {
		input := func(name string) object {
			var page struct {
				ID string `json:"capture_id"`
			}
			readPortalFixture(t, filepath.Join(dir, "pages", name+".json"), &page)
			ids := []string{page.ID}
			p := call("profile_portal", object{"capture_ids": ids, "timezone": "UTC"})
			if p["time"].(object)["status"] != "explicit_required" {
				t.Fatal("unconfirmed floating time", p)
			}
			return object{"capture_ids": ids, "source_timezone": "UTC", "time_fields": []string{"data_lectura"}, "columns": []string{"codi_variable", "valor_lectura"}}
		}
		a, b := input("a"), input("b")
		q := object{"left": a, "right": b, "grain": "hour", "require_complete": true, "limit": 20, "timezone": "UTC"}
		all := call("join_portals", q)
		if all["total_pairs"] != 256.0 || all["matched_buckets"] != 1.0 {
			t.Fatal(all)
		}
		a["match_fields"] = []string{"codi_estacio", "codi_variable"}
		b["match_fields"] = a["match_fields"]
		q["timezone"] = "Europe/Madrid"
		q["start"] = "2025-04-28T12:00:00+02:00"
		q["end"] = "2025-04-28T13:00:00+02:00"
		got := call("join_portals", q)
		if got["total_pairs"] != 16.0 || got["matched_buckets"] != 1.0 || len(got["matches"].([]any)) != 16 {
			t.Fatal(got)
		}
		for _, item := range got["matches"].([]any) {
			m := item.(object)
			if m["bucket"] != q["start"] || m["left_values"].(object)["codi_variable"] != m["right_values"].(object)["codi_variable"] {
				t.Fatal(m)
			}
		}
		q["start"], q["end"] = q["end"], "2025-04-28T14:00:00+02:00"
		if res := call("join_portals", q); res["total_pairs"] != 0.0 || res["left"].(object)["excluded"].(object)["outside_window"] != 16.0 {
			t.Fatal(res)
		}
	})
}

func savedPortalInput(t *testing.T, dir string, names ...string) object {
	t.Helper()
	var ids []string
	for _, n := range names {
		var page struct {
			ID string `json:"capture_id"`
		}
		readPortalFixture(t, filepath.Join(dir, "pages", n+".json"), &page)
		ids = append(ids, page.ID)
	}
	return object{"capture_ids": ids}
}

func TestPortalJoinFullPages(t *testing.T) {
	dir := os.Getenv("CIVIC_COMPLETE_PORTAL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_COMPLETE_PORTAL_AUDIT to the complete Barcelona tree and air queries")
	}
	left := savedPortalInput(t, dir, "barcelona-dated", "barcelona-dated-8")
	right := savedPortalInput(t, dir, "generalitat-dated", "generalitat-dated-20", "generalitat-dated-40")
	left["columns"] = []string{"codi"}
	right["columns"] = []string{"codi_eoi", "contaminant"}
	compareStdio(t, binaries(t), filepath.Join(dir, "store"), func(call func(string, object) object) {
		q := object{"left": left, "right": right, "grain": "day", "pair_radius_m": 2500, "require_complete": true, "limit": 20}
		distinct := map[string]bool{}
		seen := map[[2]int]bool{}
		for {
			got := call("join_portals", q)
			if got["total_pairs"] != 89.0 || got["distinct_point_pairs"] != 12.0 || got["left"].(object)["matched_rows"] != 11.0 || got["right"].(object)["matched_rows"] != 28.0 {
				t.Fatal(got)
			}
			for _, row := range got["matches"].([]any) {
				m := row.(object)
				pair := [2]int{int(m["left_offset"].(float64)), int(m["right_offset"].(float64))}
				if seen[pair] || pair[0] >= 11 || pair[1] >= 52 || m["bucket"] != "2026-12-02" {
					t.Fatal(m)
				}
				seen[pair] = true
				distinct[fmt.Sprint(m["left_values"].(object)["codi"], "/", m["right_values"].(object)["codi_eoi"])] = true
			}
			if got["next_offset"] == nil {
				break
			}
			if got["next_offset"] != float64(len(seen)) {
				t.Fatal("bad offset")
			}
			q["offset"] = got["next_offset"]
		}
		if len(seen) != 89 || len(distinct) != 12 {
			t.Fatal("pagination or ID multiplicity", len(seen), len(distinct))
		}
	})
}

func TestPortalProfileFieldVariants(t *testing.T) {
	dir := os.Getenv("CIVIC_EXTRA_PORTAL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_EXTRA_PORTAL_AUDIT to the four field variant captures")
	}
	compareStdio(t, binaries(t), filepath.Join(dir, "store"), func(call func(string, object) object) {
		for _, tc := range []struct{ name, space, clock, town string }{
			{"solar", "unavailable", "ambiguous", "automatic"},
			{"river", "explicit_required", "explicit_required", "unavailable"},
			{"teachers", "unavailable", "unavailable", "automatic"},
			{"sports", "automatic", "unavailable", "automatic"},
		} {
			p := call("profile_portal", savedPortalInput(t, dir, tc.name))
			if p["space"].(object)["status"] != tc.space || p["time"].(object)["status"] != tc.clock || p["municipality"].(object)["status"] != tc.town {
				t.Fatal(p)
			}
			if tc.name == "river" {
				c := p["time"].(object)["candidates"].([]any)[0].(object)
				if c["kind"] != "hour" || len(c["fields"].([]any)) != 2 || c["valid_rows"] != 10.0 {
					t.Fatal(c)
				}
			}
		}
		teachers := savedPortalInput(t, dir, "teachers")
		teachers["municipality_field"] = "codi_municipi_5"
		result := call("join_portals", object{"left": teachers, "right": savedPortalInput(t, dir, "sports"), "same_municipality": true})
		if result["total_pairs"] != 10.0 || result["matches"].([]any)[0].(object)["municipality_code"] != "08001" {
			t.Fatal(result)
		}
	})
}
