package rail

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestReliabilityReports(t *testing.T) {
	files := testStaticFiles()
	files["routes.txt"] += "A,A2,Second\n"
	files["trips.txt"] += "X,S,A,Other\n"
	s, err := parseSchedule(t.Context(), testStaticArchive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	// The same trip ID and stop sequence recur on two distinct service dates.
	trips := map[runKey]*tripReports{}
	var r ReliabilityResult
	send := func(kind string, minute string, rows ...map[string]any) {
		stamp := "2026-12-23T22:" + minute + "Z"
		r.accept(s, trips, portals.Result{Rows: rows, Realtime: &portals.RTInfo{Timestamp: stamp, FetchedAt: stamp, Kind: kind, Threshold: 90}})
	}
	one := map[string]any{"trip_id": "T", "stop_id": "01", "arrival_time": "2026-12-23T23:04:00Z"}
	two := map[string]any{"trip_id": "T", "stop_id": "02", "arrival_time": "2026-12-23T23:04:59Z"}
	send("trip_updates", "50:00", one, one, two)
	send("trip_updates", "49:59", map[string]any{"trip_id": "T", "stop_id": "01", "arrival_time": "2026-12-23T23:04:01Z"})
	send("trip_updates", "50:00", map[string]any{"trip_id": "T", "stop_id": "01", "start_date": "20261231", "arrival_time": "2026-12-31T23:05:00Z"})
	send("trip_updates", "50:00", map[string]any{"trip_id": "T", "stop_id": "01", "timestamp": "2026-12-23T22:48:29Z"}, map[string]any{"trip_id": "X", "timestamp": "2026-12-23T22:50:01Z"})
	stop := map[string]any{"trip_id": "T", "stop_id": "01", "timestamp": "2026-12-23T22:48:30Z", "status": "STOPPED_AT"}
	send("vehicle_positions", "50:00", stop, stop, map[string]any{"trip_id": "T", "stop_id": "02", "status": "STOPPED_AT"})
	if r.ExcludedTimeRows != 3 {
		t.Fatal(r)
	}
	aggregate := func(q ReliabilityRequest) ReliabilityResult {
		t.Helper()
		out := ReliabilityResult{}
		if err := out.aggregate(t.Context(), s, trips, q); err != nil {
			t.Fatal(err)
		}
		return out
	}
	q := ReliabilityRequest{ThresholdSeconds: 300, Limit: 1}
	out := aggregate(q)
	a := out.Summary
	if out.Total != 2 || !out.More || *out.Next != 1 || out.Routes[0].ID != "A" || out.Routes[0].ForecastShare != nil ||
		a.ScheduledTrips != 4 || a.ObservedTrips != 2 || *a.ObservedTripShare != 0.5 || a.StoppedAtCalls != 1 ||
		a.ComparableForecasts != 3 || a.WithinThreshold != 1 || a.Late != 1 || a.Early != 1 || *a.ForecastShare != 1.0/3 || a.HeaderTimedForecasts != 3 {
		t.Fatal(out)
	}
	q.RouteID = "R"
	q.ThresholdSeconds = 299
	if out := aggregate(q); out.Total != 1 || out.Summary.ScheduledTrips != 2 || out.Summary.Late != 2 || *out.Summary.ForecastShare != 0 {
		t.Fatal(out)
	}
	// Conflicting same-clock revisions and skipped calls supersede the
	// previous forecast. Repeated skip reports count once per scheduled call.
	skipped := map[string]any{"trip_id": "T", "stop_id": "02", "stop_schedule_relationship": "SKIPPED"}
	send("trip_updates", "51:00", one, map[string]any{"trip_id": "T", "stop_id": "01", "arrival_time": "2026-12-23T23:03:00Z"}, skipped, skipped)
	if a := aggregate(q).Summary; a.TiedCalls != 1 || a.SkippedStops != 1 || a.ComparableForecasts != 1 {
		t.Fatal(a)
	}
	send("trip_updates", "52:00", map[string]any{"trip_id": "T", "stop_id": "01", "arrival_time": "2026-12-23T23:04:00Z", "arrival_delay_seconds": 299})
	if a := aggregate(q).Summary; a.TiedCalls != 0 || a.ConflictingCalls != 1 || a.ComparableForecasts != 1 {
		t.Fatal(a)
	}
	send("trip_updates", "53:00", map[string]any{"trip_id": "T", "stop_id": "01", "arrival_time": "2026-12-23T22:53:00Z"}, map[string]any{"trip_id": "T", "stop_id": "02", "stop_schedule_relationship": "NO_DATA"})
	if a := aggregate(q).Summary; a.MissingArrivalCalls != 1 || a.PastCalls != 1 || a.ComparableForecasts != 1 {
		t.Fatal(a)
	}
	cancel := map[string]any{"trip_id": "T", "start_date": "20261231", "schedule_relationship": "CANCELED"}
	send("trip_updates", "54:00", cancel, cancel)
	if a := aggregate(q).Summary; a.ReportedCancellations != 1 || *a.CancellationShare != 0.5 || a.ForecastShare != nil || a.ComparableForecasts != 0 || a.StoppedAtCalls != 1 {
		t.Fatal(a)
	}
}

func TestReliabilityEmptyAndBounds(t *testing.T) {
	root := t.TempDir()
	e, err := install(t.Context(), root, PrepareRequest{Source: "fgc"}, "2026-12-23T12:00:00Z", testStaticArchive(t, testStaticFiles()))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []ReliabilityRequest{{ThresholdSeconds: -1}, {ThresholdSeconds: 3601}, {Limit: 21}, {From: "2026-12-23"}, {Until: "not a date"}, {From: "2026-12-23T12:00:00Z", Until: "2026-12-23T12:00:00Z"}} {
		q.ScheduleID = e.ID
		if _, err := Reliability(t.Context(), root, q); err == nil {
			t.Fatal(q)
		}
	}
	r, err := Reliability(t.Context(), root, ReliabilityRequest{ScheduleID: e.ID})
	if err != nil || r.Total != 0 || r.Summary.ForecastShare != nil || r.Summary.ObservedTripShare != nil || r.Summary.CancellationShare != nil || r.ThresholdSeconds != 300 {
		t.Fatal(r, err)
	}
}

func TestRailReliabilityReal(t *testing.T) {
	audit := os.Getenv("CIVIC_RAIL_AUDIT")
	if audit == "" {
		t.Skip("set CIVIC_RAIL_AUDIT to the verified operator directory")
	}
	root := filepath.Join(audit, "store")
	dir, err := List(root, struct{}{})
	if err != nil || len(dir.Editions) != 3 {
		t.Fatal(dir, err)
	}
	for _, e := range dir.Editions {
		q := ReliabilityRequest{ScheduleID: e.ID}
		r, err := Reliability(t.Context(), root, q)
		if err != nil {
			t.Fatal(err)
		}
		sum := r.Summary
		counts, _ := json.Marshal(sum)
		t.Logf("%s observations %d distinct %d stale %d routes %d excluded_time_rows %d unlinked_trip_rows %d %s", e.Source.Key, r.Observations, r.Distinct, r.Stale, r.Total, r.ExcludedTimeRows, r.UnlinkedTripRows, counts)
		if sum.ObservedTrips > sum.ScheduledTrips || sum.ObservedTrips == 0 || sum.ComparableForecasts != sum.WithinThreshold+sum.Early+sum.Late || len(r.Evidence) != 64 ||
			!reflect.DeepEqual(r.ServiceDates, []string{"20261223"}) {
			t.Fatal(r)
		}
		switch e.Source.Key {
		case "fgc":
			// A separate protoc and CSV join found 202 exact calls and one
			// sibling platform from fresh entities, with 18 past events.
			if sum.ScheduledTrips != 2027 || r.Observations != 11 || r.Distinct != 6 || r.Stale != 5 || sum.HeaderTimedForecasts != 0 || sum.StoppedAtCalls != 0 ||
				sum.ObservedTrips != 17 || sum.PastCalls != 18 || sum.WithinThreshold != 182 || sum.ComparableForecasts != 185 {
				t.Fatal(sum)
			}
		case "renfe_cercanias":
			// Across seven snapshots protoc reported 38 cancellation entities
			// for 11 distinct Cercanías trips and 119 for 15 AV/LD/MD trips.
			// Independently keeping the latest stop prediction from the raw
			// snapshots left two tied revisions and 80 past event times.
			if sum.ScheduledTrips != 4678 || r.Observations != 14 || r.Distinct != 14 || sum.HeaderTimedForecasts != sum.ComparableForecasts || sum.ReportedCancellations != 11 ||
				sum.TiedCalls != 2 || sum.PastCalls != 80 || sum.ComparableForecasts != 807 || sum.WithinThreshold != 543 {
				t.Fatal(sum)
			}
			q.From = "2026-12-23T20:26:52+01:00"
			q.Until = "2026-12-23T19:27:00Z"
			first, err := Reliability(t.Context(), root, q)
			if err != nil || first.Observations != 1 || first.Summary.ReportedCancellations != 7 || first.Summary.SkippedStops+first.UnlinkedSkippedRows != 55 || first.Summary.StoppedAtCalls != 0 {
				t.Fatal(first, err)
			}
			q.RouteID = first.Routes[0].ID
			one, err := Reliability(t.Context(), root, q)
			if err != nil || one.Total != 1 || !reflect.DeepEqual(one.Summary, first.Routes[0].ReliabilityCounts) || one.Evidence != first.Evidence {
				t.Fatal(one, err)
			}
		case "renfe_ld":
			if sum.ScheduledTrips != 1550 || r.Stale != 7 || sum.ConflictingCalls == 0 || sum.ComparableForecasts != 0 || sum.ForecastShare != nil || sum.StoppedAtCalls != 0 || sum.ReportedCancellations != 15 {
				t.Fatal(sum)
			}
		default:
			t.Fatal(e.Source)
		}
	}
}
