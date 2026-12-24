package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Fixed counts come from independent CSV and protoc checks on the archived
// editions. The separate live check has no assumptions about current volumes.
func TestRailOffline(t *testing.T) {
	dir := os.Getenv("CIVIC_RAIL_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_RAIL_AUDIT to the verified railway audit")
	}
	store, bin := filepath.Join(dir, "store"), binaries(t)
	compareStdio(t, bin, store, func(call func(string, object) object) {
		ids := map[string]string{}
		for _, item := range call("list_gtfs_schedules", object{})["schedules"].([]any) {
			edition := item.(object)
			key := edition["publisher"].(object)["source"].(string)
			ids[key] = edition["schedule_id"].(string)
		}
		for _, ref := range []struct {
			key                                     string
			trips, calls, active, dayCalls, missing int
		}{
			{"fgc", 20986, 250586, 2027, 24057, 0},
			{"renfe_cercanias", 130290, 1802691, 4678, 64998, 14},
			{"renfe_ld", 5249, 47212, 1550, 13856, 0},
		} {
			id := ids[ref.key]
			if len(id) != 64 {
				t.Fatalf("missing schedule for %s", ref.key)
			}
			page := call("read_gtfs_schedule", object{"schedule_id": id, "service_date": "20261223", "limit": 2})
			edition := page["schedule"].(object)
			if edition["schedule_id"] != id || edition["trips"] != float64(ref.trips) || edition["stop_times"] != float64(ref.calls) ||
				page["active_trips"] != float64(ref.active) || page["total"] != float64(ref.dayCalls) ||
				page["active_trips_without_stop_times"] != float64(ref.missing) || len(page["rows"].([]any)) != 2 || page["next_offset"] != 2.0 {
				t.Fatalf("%s schedule counts differ: %v", ref.key, page)
			}
			t.Logf("%s covers %v trips and %v calls on %v", ref.key, page["active_trips"], page["total"], page["service_date"])
		}

		// SG is the parent station. A 24:xx service clock rolls into the
		// next local day while keeping the original service date.
		late := call("read_gtfs_schedule", object{"schedule_id": ids["fgc"], "service_date": "20261223", "trip_id": "6c4bdae302747640fd55c10d40|6f2dc6e40b", "stop_id": "SG"})
		if late["total"] != 1.0 {
			t.Fatalf("unexpected FGC station matches: %v", late["total"])
		}
		stop := late["rows"].([]any)[0].(object)
		if stop["stop_id"] != "SG1" || stop["arrival_time"] != "24:00:30" || stop["arrival_utc"] != "2026-12-23T23:00:30Z" {
			t.Fatalf("unexpected post-midnight stop: %v", stop)
		}

		history := call("get_gtfs_history", object{"source": "fgc", "kind": "trip_updates", "limit": 2})
		entries := history["entries"].([]any)
		if len(entries) == 0 || len(entries) != min(2, int(history["total"].(float64))) {
			t.Fatal("inconsistent railway history page")
		}
		for _, raw := range entries {
			e := raw.(object)
			capture, ok := e["capture_id"].(string)
			if !ok || len(capture) != 64 || e["schedule_id"] != ids["fgc"] {
				t.Fatalf("inconsistent FGC history entry: %v", e)
			}
		}
		rt := os.Getenv("CIVIC_GTFS_AUDIT")
		if rt == "" {
			e := entries[0].(object)
			call("match_gtfs_rt", object{"capture_id": e["capture_id"], "schedule_id": e["schedule_id"], "limit": 2})
			t.Log("set CIVIC_GTFS_AUDIT to compare all 13 reference encodings")
			return
		}
		// The Renfe notices in 08 and 09 include Cercanías route selectors.
		for i := 1; i <= 13; i++ {
			file := filepath.Join(rt, "captures", fmt.Sprintf("%02d.json", i))
			b, err := os.ReadFile(file)
			check(t, err)
			var saved object
			check(t, json.Unmarshal(b, &saved))
			source := "fgc"
			if i >= 10 {
				source = "renfe_ld"
			} else if i >= 4 {
				source = "renfe_cercanias"
			}
			result := call("match_gtfs_rt", object{"schedule_id": ids[source], "capture_id": saved["capture_id"], "limit": 2})
			summary := result["summary"].(object)
			rows := result["rows"].([]any)
			if summary["rows"] != saved["realtime"].(object)["rows"] || len(rows) != 2 {
				t.Fatalf("%s expected full-feed counts and a two-row page, got %v", file, summary)
			}
			for j, raw := range rows {
				row := raw.(object)
				if status, _ := row["status"].(string); status == "" || !reflect.DeepEqual(row["realtime"], saved["rows"].([]any)[j]) {
					t.Fatalf("%s row %d lost its status or realtime record", file, j)
				}
			}
			status := summary["status"].(object)
			switch i {
			case 1:
				if status["exact_stop"] != 59.0 {
					t.Fatal(summary)
				}
			case 2:
				if status["exact_stop"] != 942.0 || status["other_platform"] != 16.0 {
					t.Fatal(summary)
				}
				first := rows[0].(object)
				planned := first["planned"].(object)
				if first["arrival_delta_seconds"] != 142.0 || planned["arrival_utc"] != "2026-12-23T19:22:15Z" || planned["stop_id"] != "MG2" {
					t.Fatalf("unexpected FGC time comparison: %v", first)
				}
			case 3:
				if status["parent_station"] != 165.0 || status["station_only"] != 12.0 {
					t.Fatal(summary)
				}
			case 6, 7:
				if summary["canceled_entities"] != 7.0 || summary["skipped_stops"] != 55.0 || status["ambiguous_stop"] != 3.0 {
					t.Fatal(summary)
				}
			case 12, 13:
				if summary["canceled_entities"] != 17.0 || summary["comparable_arrivals"] != 204.0 || summary["delay_conflicts"].(float64) < 204 {
					t.Fatal(summary)
				}
			}
			t.Logf("capture %02d %s: %v", i, source, summary)
		}
	})
}

func TestRailLive(t *testing.T) {
	if os.Getenv("CIVIC_RAIL_LIVE") != "1" {
		t.Skip("set CIVIC_RAIL_LIVE=1 for live FGC schedule and realtime acquisition")
	}
	store, bin := t.TempDir(), binaries(t)
	var id string
	captured := map[string]bool{}
	func() {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(bin, "civic-data-mcp"), "-store", store, "-online")
		client := mcp.NewClient(&mcp.Implementation{Name: "rail-live", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		check(t, err)
		defer session.Close()
		call := func(name string, args object) object {
			t.Helper()
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
			check(t, err)
			if res.IsError || len(res.Content) != 1 {
				t.Fatalf("%s failed: %.250v", name, res.Content)
			}
			var fallback object
			check(t, json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &fallback))
			if !reflect.DeepEqual(fallback, res.StructuredContent) {
				t.Fatalf("inconsistent %s", name)
			}
			return fallback
		}
		edition := call("prepare_gtfs", object{"source": "fgc"})
		id = edition["schedule_id"].(string)
		if len(id) != 64 || edition["trips"].(float64) <= 0 {
			t.Fatal("invalid live FGC schedule")
		}
		batch := call("capture_gtfs", object{"schedule_ids": []string{id}})
		entries := batch["entries"].([]any)
		if len(entries) != 3 {
			t.Fatalf("incomplete FGC acquisition: %v", batch)
		}
		for _, item := range entries {
			e := item.(object)
			cid, ok := e["capture_id"].(string)
			if !ok || len(cid) != 64 || captured[cid] || e["schedule_id"] != id {
				t.Fatalf("invalid capture: %v", e)
			}
			captured[cid] = true
		}
	}()
	// Restart the server with no online flag. Every receipt must still resolve
	// to the same schedule and original feed in both CLI and MCP.
	compareStdio(t, bin, store, func(call func(string, object) object) {
		for _, kind := range []string{"vehicle_positions", "trip_updates", "alerts"} {
			h := call("get_gtfs_history", object{"source": "fgc", "kind": kind, "limit": 2})
			if h["total"] != 1.0 || len(h["entries"].([]any)) != 1 {
				t.Fatalf("expected one saved %s snapshot", kind)
			}
			e := h["entries"].([]any)[0].(object)
			cid := e["capture_id"].(string)
			if !captured[cid] || e["schedule_id"] != id {
				t.Fatalf("unknown %s history entry", kind)
			}
			delete(captured, cid)
			page := call("replay_portal", object{"capture_id": cid})
			result := call("match_gtfs_rt", object{"schedule_id": id, "capture_id": cid, "limit": 2})
			info := page["realtime"].(object)
			if info["kind"] != kind || result["summary"].(object)["rows"] != info["rows"] {
				t.Fatalf("wrong feed or incomplete join for %s", kind)
			}
			t.Logf("FGC %s: %v", kind, result["summary"])
		}
	})
}
