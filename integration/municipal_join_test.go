package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type municipalReference struct {
	city, stations                             string
	schools, airSites, directory               int
	airRows, slots, schoolAir, schoolDirectory int
}

// The reference counts come from the 2024/25 school directory and April
// 2025 captures. Air rows need at least one numeric slot. Pairs use unique
// point IDs within 1 km, including dismantled sites in the static directory.
func TestMunicipalJoinStdio(t *testing.T) {
	store := os.Getenv("CIVIC_CATALONIA_STORE")
	if store == "" {
		t.Skip("set CIVIC_CATALONIA_STORE to the audited Catalonia releases")
	}
	bin := binaries(t)
	for _, tc := range []municipalReference{
		{"badalona", "WU", 116, 1, 2, 145, 3393, 35, 40},
		{"girona", "XJ", 84, 1, 2, 210, 4976, 42, 18},
		{"granollers", "YM", 48, 1, 1, 180, 4269, 15, 20},
		{"l-hospitalet-de-llobregat", "", 130, 1, 0, 120, 2792, 48, 0},
		{"lleida", "VK,YJ", 115, 1, 5, 240, 5644, 45, 15},
		{"mataro", "", 76, 1, 1, 240, 5660, 37, 33},
		{"olot", "YB", 28, 0, 2, 0, 0, 0, 9},
		{"reus", "", 76, 1, 0, 210, 4900, 12, 0},
		{"sabadell", "XF", 134, 1, 1, 145, 3280, 29, 0},
		{"sant-cugat-del-valles", "XV", 70, 1, 1, 120, 2828, 20, 16},
		{"tarragona", "XE", 89, 4, 1, 750, 17417, 40, 3},
		{"terrassa", "YK", 126, 1, 1, 206, 4776, 24, 7},
		{"vic", "XO", 33, 1, 2, 150, 3576, 4, 8},
		{"vilanova-i-la-geltru", "YR", 38, 1, 1, 240, 5642, 21, 7},
	} {
		t.Run(tc.city, func(t *testing.T) {
			compareStdio(t, bin, store, func(call func(string, object) object) {
				pins := municipalPins(t, call, tc.city)
				ids := []string{pins["schools-2024"]}
				want := []int{tc.schools}
				if tc.airSites > 0 {
					ids = append(ids, pins["air-2025-04"])
					want = append(want, tc.airSites)
				}
				if tc.directory > 0 {
					ids = append(ids, pins["xema-stations"])
					want = append(want, tc.directory)
				}
				inventory := call("join_sources", object{"snapshot_ids": ids, "grain": "snapshot", "pair_radius_m": 1000})
				tc.checkInventory(t, inventory, want)

				q := object{"snapshot_ids": ids, "grain": "day", "pair_radius_m": 1000,
					"start": "2025-04-01T00:00:00+02:00", "end": "2025-05-01T00:00:00+02:00"}
				if tc.stations != "" {
					q["snapshot_ids"] = append(ids, pins["xema-2025-04"])
				}
				// Air-only cities run once without a weather station.
				for _, code := range strings.Split(tc.stations, ",") {
					if code != "" {
						q["weather_station"] = code
					}
					page := call("join_sources", q)
					tc.checkApril(t, page, code)
					if tc.city == "girona" {
						checkGironaCircle(t, call, q)
						q["cursor"] = page["next_cursor"]
						last := call("join_sources", q)
						if last["next_cursor"] != "" || !reflect.DeepEqual(last["spatial_pairs"], page["spatial_pairs"]) {
							t.Fatal("spatial matches changed on the second page")
						}
						for i, hours := range []float64{22, 24, 2} {
							cells := last["rows"].([]any)[7+i].(object)["cells"].([]any)
							if cells[0] != nil || cells[2] != nil || cells[3].(object)["records"] != hours {
								t.Fatalf("unexpected local day %d or repeated static records: %v", 28+i, cells)
							}
						}
						checkMunicipalBundle(t, bin, store, last)
					}
				}
			})
		})
	}
}

func (tc municipalReference) checkInventory(t *testing.T, inventory object, want []int) {
	t.Helper()
	layers := inventory["layers"].([]any)
	for i, n := range want {
		if got := layers[i].(object)["window"].(object)["records"]; got != float64(n) {
			t.Fatalf("inventory layer %d has %v points, want %d", i, got, n)
		}
	}
	pairs := map[string]int{}
	for _, item := range inventory["spatial_pairs"].([]any) {
		p := item.(object)
		if p["left_layer"] == 0.0 {
			right := layers[int(p["right_layer"].(float64))].(object)
			pairs[right["kind"].(string)] = int(p["matches"].(float64))
		}
	}
	if len(pairs) != len(want)-1 || pairs["air"] != tc.schoolAir || pairs["xema-stations"] != tc.schoolDirectory {
		t.Fatalf("wrong school pairs %v", pairs)
	}
}

func (tc municipalReference) checkApril(t *testing.T, page object, code string) {
	t.Helper()
	joint, hours := 30.0, 48.0
	if code != "" {
		joint = 3.0
	}
	if code == "XF" {
		joint, hours = 4, 50 // Two precipitation-only hours on April 4.
	}
	if page["city"] != tc.city || page["buckets"] != 30.0 || page["joint_buckets"] != joint || page["next_cursor"] == "" {
		t.Fatalf("unexpected April coverage %v/%v", page["joint_buckets"], page["buckets"])
	}
	layers := page["layers"].([]any)
	if tc.airSites > 0 {
		air := layers[1].(object)["window"].(object)
		if air["records"] != float64(tc.airRows) || air["metrics"].(object)["numeric_slots"] != float64(tc.slots) {
			t.Fatalf("unexpected station-day-pollutant coverage %v", air)
		}
	}
	if code != "" {
		weather := layers[len(layers)-1].(object)["window"].(object)
		if page["joint_with_complete_weather"] != 3.0 {
			t.Fatal("expected 3 days with at least one complete weather hour")
		}
		if weather["records"] != hours || weather["metrics"].(object)["complete_hours"] != 48.0 {
			t.Fatalf("unexpected weather coverage at %s: %v", code, weather)
		}
	}
	// Only Vic and Tarragona have an April air site within 1 km of a
	// reporting XEMA station. Static references have no joint time count.
	reported := false
	for _, entry := range page["spatial_pairs"].([]any) {
		pair := entry.(object)
		if pair["joint_buckets"] == nil {
			continue
		}
		if reported || pair["left_layer"] != 1.0 || pair["right_layer"] != 2.0 {
			t.Fatal("joint time count on a duplicate or static pair")
		}
		reported = true
		if code == "XO" || code == "XE" {
			if pair["matches"] != 1.0 || pair["joint_buckets"] != 3.0 {
				t.Fatalf("expected one nearby reporting site and three shared days: %v", pair)
			}
			example := pair["examples"].([]any)[0].(object)
			if example["right_key"] != code || example["joint_buckets"] != 3.0 {
				t.Fatalf("wrong station or shared dates: %v", example)
			}
		} else if pair["matches"] != 0.0 || pair["joint_buckets"] != 0.0 {
			t.Fatalf("distant sites reported shared local dates: %v", pair)
		}
	}
	if reported != (tc.airSites > 0 && code != "") {
		t.Fatal("unexpected availability of pair-specific date counts")
	}
}

func checkGironaCircle(t *testing.T, call func(string, object) object, base object) {
	t.Helper()
	// A 1 km circle around air site 17079003 excludes station XJ.
	q := maps.Clone(base)
	delete(q, "pair_radius_m")
	q["lat"], q["lon"], q["radius_m"] = 41.97638, 2.8165, 1000
	page := call("join_sources", q)
	layers := page["layers"].([]any)
	if page["joint_buckets"] != 0.0 || layers[0].(object)["window"].(object)["records"] != 42.0 ||
		layers[1].(object)["window"].(object)["records"] != 210.0 || layers[3].(object)["outside_area"] != 48.0 {
		t.Fatal("circle should retain nearby schools and air readings but exclude XJ")
	}
}

func municipalPins(t *testing.T, call func(string, object) object, city string) map[string]string {
	t.Helper()
	pins := map[string]string{}
	for _, entry := range call("discover_sources", object{"city": city})["matches"].([]any) {
		s := entry.(object)
		id, ok := s["pinned_snapshot_id"].(string)
		if !ok {
			t.Fatalf("missing installed pin for %v", s["source_key"])
		}
		pins[strings.TrimPrefix(s["source_key"].(string), city+"-")] = id
	}
	return pins
}

func checkMunicipalBundle(t *testing.T, bin, store string, result object) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "join.zip")
	exported := cli(t, bin, store, object{"evidence_id": result["evidence_id"]}, "export_evidence", "-out", path)
	target := filepath.Join(t.TempDir(), "restored")
	if got := cli(t, bin, target, nil, "import_evidence", "-archive", path); !reflect.DeepEqual(got, exported) {
		t.Fatal("municipal bundle summary changed")
	}
	verifyJoinReceipt(t, bin, target, result)
}

func TestMunicipalJoinRejections(t *testing.T) {
	store := os.Getenv("CIVIC_CATALONIA_STORE")
	if store == "" {
		t.Skip("set CIVIC_CATALONIA_STORE to the audited Catalonia releases")
	}
	bin := binaries(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	server := exec.CommandContext(ctx, filepath.Join(bin, "civic-data-mcp"), "-store", store)
	client := mcp.NewClient(&mcp.Implementation{Name: "municipal-errors", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: server}, nil)
	check(t, err)
	defer session.Close()
	call := func(name string, q object) object {
		return cli(t, bin, store, q, name)
	}
	girona, reus := municipalPins(t, call, "girona"), municipalPins(t, call, "reus")
	for _, q := range []object{
		{"snapshot_ids": []string{girona["schools-2026"], girona["air-2025-04"]}, "grain": "day", "pair_radius_m": 1000, "start": "2025-04-01T00:00:00+02:00", "end": "2025-05-01T00:00:00+02:00"},
		{"snapshot_ids": []string{girona["air-2025-04"], girona["xema-2025-04"]}, "grain": "day", "weather_station": "XJ", "lat": 41.97638, "lon": 2.8165, "radius_m": 500, "start": "2025-04-01T00:00:00+02:00", "end": "2025-05-01T00:00:00+02:00"},
		{"snapshot_ids": []string{girona["schools-2024"], reus["air-2025-04"]}, "grain": "snapshot", "pair_radius_m": 1000},
		{"snapshot_ids": []string{girona["air-2025-04"], girona["xema-2025-04"]}, "grain": "hour", "weather_station": "XJ",
			"start": "2025-04-01T00:00:00+02:00", "end": "2025-05-01T00:00:00+02:00"},
	} {
		b, err := json.Marshal(q)
		check(t, err)
		cmd := exec.CommandContext(ctx, filepath.Join(bin, "civic"), "-store", store, "join_sources")
		cmd.Stdin = bytes.NewReader(b)
		out, err := cmd.CombinedOutput()
		var failure object
		if err == nil || json.Unmarshal(out, &failure) != nil || failure["code"] != "incompatible_snapshots" {
			t.Fatalf("expected incompatible snapshots, got %s", out)
		}
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "join_sources", Arguments: q})
		check(t, err)
		if !res.IsError || len(res.Content) != 1 {
			t.Fatal("MCP accepted incompatible snapshots")
		}
		var got object
		check(t, json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &got))
		if !reflect.DeepEqual(got, failure) {
			t.Fatalf("MCP error %v differs from CLI error %v", got, failure)
		}
	}
}

func TestMunicipalVicExample(t *testing.T) {
	store := os.Getenv("CIVIC_CATALONIA_STORE")
	if store == "" {
		t.Skip("set CIVIC_CATALONIA_STORE to the audited Catalonia releases")
	}
	payload, err := os.ReadFile("../examples/vic-join.json")
	check(t, err)
	var question object
	check(t, json.Unmarshal(payload, &question))
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		plan := call("plan_query", question)
		if plan["tool"] != "join_sources" || plan["status"] != "ready" {
			t.Fatal(plan["issues"])
		}
		q := plan["arguments"].(object)
		q["where"] = []object{{"layer": 0, "column": "contaminant", "equals": "NO2"}, {"layer": 2, "column": "codi_centre", "equals": "08031034"}}
		p := call("join_sources", q)
		air := p["layers"].([]any)[0].(object)
		window := air["window"].(object)
		if air["filtered"] != 120.0 || window["records"] != 30.0 || window["metrics"].(object)["numeric_slots"] != 715.0 || len(window["ranges"].(object)) != 1 {
			t.Fatal("wrong pollutant filter", window)
		}
		q["cursor"] = p["next_cursor"]
		last := call("join_sources", q)
		for i, v := range last["rows"].([]any) {
			row := v.(object)
			if i < 7 && row["paired_air_ids"] != nil || i >= 7 && !reflect.DeepEqual(row["paired_air_ids"], []any{"08298008"}) {
				t.Fatal(row["start"], row["paired_air_ids"])
			}
		}
		receipt := call("get_evidence", object{"evidence_id": last["evidence_id"]})
		if !reflect.DeepEqual(receipt["join"], last) {
			t.Fatal("filtered evidence changed")
		}
	})
}
