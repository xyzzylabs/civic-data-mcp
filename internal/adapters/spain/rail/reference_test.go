package rail

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// The independent operator checks use raw CSV and publisher JSON or protoc.
// Each Renfe pair was captured with the same header timestamp. It is safe to
// compare those exact Protobuf and JSON editions against one reference here.
func TestRailReference(t *testing.T) {
	dir, rt := os.Getenv("CIVIC_RAIL_AUDIT"), os.Getenv("CIVIC_GTFS_AUDIT")
	if dir == "" || rt == "" {
		t.Skip("set CIVIC_RAIL_AUDIT and CIVIC_GTFS_AUDIT to the verified operator directories")
	}
	root := t.TempDir()
	data := func(t *testing.T, path ...string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(path...))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	type counts = map[string]int
	var fgc struct {
		Date   string
		Day    struct{ Calls, Trips int } `json:"on_day"`
		Update struct {
			Seconds map[string]counts `json:"seconds_from_schedule"`
			Changes counts            `json:"platform_changes"`
		} `json:"02"`
	}
	var refs map[string]json.RawMessage
	var renfe map[string]map[string]counts
	b := data(t, dir, "fgc", "expected.json")
	if err := json.Unmarshal(b, &fgc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &refs); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data(t, dir, "renfe", "expected.json"), &renfe); err != nil {
		t.Fatal(err)
	}

	eds := map[string]Edition{}
	for _, name := range []string{"fgc", "cercanias", "ld"} {
		portal, key := "renfe", "renfe_"+name
		want := renfe[name]["static"]
		if name == "fgc" {
			portal, key = "fgc", "fgc"
			want = counts{"active_trips": fgc.Day.Trips, "active_stop_times": fgc.Day.Calls}
		}
		var rec struct {
			File, SHA256, URL string
			Fetched           string `json:"fetched_at"`
			Downloaded        string `json:"downloaded_at"`
		}
		dec := json.NewDecoder(bytes.NewReader(data(t, dir, portal, "receipts.ndjson")))
		for rec.File != name+".zip" {
			if err := dec.Decode(&rec); err != nil {
				t.Fatalf("missing receipt for %s: %v", name, err)
			}
		}
		when := rec.Fetched
		if when == "" {
			when = rec.Downloaded
		}
		if rec.SHA256 == "" {
			t.Fatalf("missing digest for %s", name)
		}
		e, err := install(t.Context(), root, PrepareRequest{Source: key, SHA256: rec.SHA256}, when, data(t, dir, portal, rec.File))
		if err != nil || e.Source.URL != rec.URL {
			t.Fatalf("%s install: %+v %v", name, e, err)
		}
		eds[name] = e
		day, err := Read(t.Context(), root, Query{ScheduleID: e.ID, Date: fgc.Date, Limit: 1})
		if err != nil || !day.InRange || day.Total != want["active_stop_times"] || day.ActiveTrips != want["active_trips"] || day.Missing != want["active_trips_without_times"] {
			t.Fatalf("%s active schedule: %+v %v", name, day, err)
		}
	}

	// Renfe alerts refer to the network. Check each alert snapshot against
	// both schedules, including the smaller set of common stop identifiers.
	for _, group := range []struct {
		name  string
		files []int
	}{
		{"fgc", []int{1, 2, 3}},
		{"cercanias", []int{4, 5, 6, 7, 8, 9}},
		{"ld", []int{8, 9, 10, 11, 12, 13}},
	} {
		for _, n := range group.files {
			key := fmt.Sprintf("%02d", n)
			t.Run(group.name+"/"+key, func(t *testing.T) {
				var saved struct {
					ID string `json:"capture_id"`
				}
				if err := json.Unmarshal(data(t, rt, "captures", key+".json"), &saved); err != nil {
					t.Fatal(err)
				}
				page, err := portals.CopyCapture(t.Context(), filepath.Join(rt, "store"), root, saved.ID)
				if err != nil || page.Realtime == nil {
					t.Fatalf("copy capture %s: %v", key, err)
				}
				q := MatchRequest{ScheduleID: eds[group.name].ID, CaptureID: saved.ID, Limit: 20}
				got, err := Match(t.Context(), root, q)
				if err != nil {
					t.Fatal(err)
				}
				sum := got.Summary
				t.Logf("%s %s %+v", got.Feed.Kind, got.Feed.Encoding, sum)
				if got.CaptureID != q.CaptureID || got.Schedule.ID != q.ScheduleID || got.Total != sum.Rows || got.Total <= len(page.Rows) {
					t.Fatal("expected entire original feed")
				}
				if group.name == "fgc" {
					var ref struct {
						ID     string `json:"capture_id"`
						Counts counts
					}
					if err := json.Unmarshal(refs[key], &ref); err != nil {
						t.Fatal(err)
					}
					c := ref.Counts
					if saved.ID != ref.ID || sum.Entities != c["entities"] || sum.Rows != c["rows"] || sum.ActiveTrips != c["active_trip"] {
						t.Fatal("FGC coverage differs from reference")
					}
					for _, status := range []string{"exact_stop", "other_platform", "station_only", "parent_station"} {
						if sum.Status[status] != c[status] {
							t.Errorf("%s: expected %d, got %d", status, c[status], sum.Status[status])
						}
					}
					if n == 2 {
						changes := counts{}
						var arrivals, departures int64
						for {
							for _, r := range got.Rows {
								if r.Arrival == nil || r.Departure == nil || r.Planned == nil || r.Date != fgc.Date {
									t.Fatal("missing scheduled event")
								}
								arrivals += *r.Arrival
								departures += *r.Departure
								if r.Status == "other_platform" {
									changes[r.Planned.StopID+" -> "+str(r.Realtime, "stop_id")]++
								}
							}
							if !got.More {
								break
							}
							if got.Next == nil || *got.Next != q.Offset+q.Limit {
								t.Fatal("invalid next_offset")
							}
							q.Offset = *got.Next
							got, err = Match(t.Context(), root, q)
							if err != nil {
								t.Fatal(err)
							}
						}
						if !maps.Equal(changes, fgc.Update.Changes) || arrivals != int64(fgc.Update.Seconds["arrival"]["sum"]) || departures != int64(fgc.Update.Seconds["departure"]["sum"]) {
							t.Errorf("FGC platform or event differences: %v %d %d", changes, arrivals, departures)
						}
					}
					return
				}
				feed := got.Feed.Kind
				if group.name == "ld" && feed != "alerts" {
					feed += "_LD"
				}
				c := renfe[group.name]["capture/"+feed]
				stamp, err := time.Parse(time.RFC3339, got.Feed.Timestamp)
				if err != nil || stamp.Unix() != int64(c["header_unix"]) || sum.Rows != c["rows"] || sum.Entities != c["entities"] {
					t.Fatal("wrong Renfe edition or expansion")
				}
				if sum.ActiveTrips != c["active_trip_rows"] || sum.Canceled != c["cancelled_trips"] || sum.Skipped != c["skipped_stops"] || sum.Conflicts != c["inconsistent_delays"] || sum.Arrivals != c["arrival_times"] {
					t.Fatal("Renfe trip or arrival counts differ from reference")
				}
				for status, metric := range map[string]string{"exact_stop": "unique_stop_rows", "trip_only": "without_stop_id", "ambiguous_stop": "ambiguous_stop", "stop_not_on_trip": "stop_not_on_trip", "route_only": "route_found", "station_only": "stop_found"} {
					if sum.Status[status] != c[metric] {
						t.Errorf("%s: expected %d, got %d", status, c[metric], sum.Status[status])
					}
				}
				if sum.Conflicts > 0 {
					q.ConflictsOnly = true
					bad, err := Match(t.Context(), root, q)
					if err != nil || bad.Total != sum.Conflicts || bad.Summary.Rows != sum.Rows {
						t.Fatal("conflict filter changed coverage", err)
					}
					for _, r := range bad.Rows {
						delay, ok := r.Realtime["arrival_delay_seconds"].(int)
						if !ok || r.Arrival == nil || *r.Arrival == int64(delay) || !r.Conflict {
							t.Fatal("lost published or calculated delay")
						}
					}
				}
			})
		}
	}
}
