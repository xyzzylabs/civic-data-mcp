package rail

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func anchorFixture(t *testing.T) (string, string) {
	t.Helper()
	files := testStaticFiles()
	files["stops.txt"] = "stop_id,stop_name,parent_station,stop_lat,stop_lon\n01,One,P,41.30,2.05\n02,Two,,41.48,2.25\nP,Station,,41.40,2.20\n03,Outside,,41.29999,2.1\n04,Missing,,,\n"
	root := t.TempDir()
	e, err := install(t.Context(), root, PrepareRequest{Source: "fgc"}, "2026-12-23T12:00:00Z", testStaticArchive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	return root, e.ID
}

func TestRailAnchorScheduled(t *testing.T) {
	root, id := anchorFixture(t)
	q := AnchorRequest{ScheduleID: id, Mode: "scheduled", ServiceDate: "20261223", TripID: "T", RouteID: "R"}
	start := time.Date(2026, 12, 23, 22, 59, 0, 0, time.UTC)
	end := start.Add(11 * time.Minute)
	first, err := Select(t.Context(), root, q, start, end)
	if err != nil || first.Examined != 2 || first.Total != 1 || first.Excluded["outside_window"] != 1 || len(first.Anchors) != 1 {
		t.Fatal(first, err)
	}
	a := first.Anchors[0]
	if a.At != "2026-12-23T23:59:00+01:00" || a.StopID != "01" || a.Parent != "P" || a.StopSequence == nil || *a.StopSequence != 1 || a.Status != "scheduled_arrival" || a.Lat != 41.3 || a.Lon != 2.05 {
		t.Fatal(a)
	}
	next, err := Select(t.Context(), root, q, end, end.Add(time.Second))
	if err != nil || len(next.Anchors) != 1 || next.Excluded["outside_window"] != 1 {
		t.Fatal(next, err)
	}
	a = next.Anchors[0]
	if a.At != "2026-12-24T00:10:00+01:00" || a.Date != "20261223" || a.StopID != "02" || a.Lat != 41.48 || a.Lon != 2.25 {
		t.Fatal(a)
	}
	q.StopID = "P"
	parent, err := Select(t.Context(), root, q, start, end.Add(time.Second))
	if err != nil || len(parent.Anchors) != 1 || parent.Anchors[0].StopID != "01" || parent.Excluded["filter"] != 1 {
		t.Fatal(parent, err)
	}
	q.ServiceDate = "20261230"
	removed, err := Select(t.Context(), root, q, start.AddDate(0, 0, 7), end.AddDate(0, 0, 7))
	if err != nil || removed.Examined != 0 || removed.Total != 0 {
		t.Fatal(removed, err)
	}
}

func TestRailAnchorStation(t *testing.T) {
	root, id := anchorFixture(t)
	q := AnchorRequest{ScheduleID: id, Mode: "station", StopID: "P", Limit: 1}
	// The two local 02:00 readings refer to distinct elapsed hours.
	start := time.Date(2025, 10, 26, 0, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	for i, want := range []string{"2025-10-26T02:00:00+02:00", "2025-10-26T02:00:00+01:00"} {
		p, err := Select(t.Context(), root, q, start, end)
		if err != nil || p.Total != 2 || p.Examined != 2 || len(p.Anchors) != 1 || p.More != (i == 0) || (p.Next != nil) != p.More {
			t.Fatal(p, err)
		}
		a := p.Anchors[0]
		if a.Status != "site_only" || a.At != want || a.StopID != "P" || a.TripID != "" || a.Date != "" || a.Lat != 41.4 || a.Lon != 2.2 {
			t.Fatal(a)
		}
		if p.More {
			q.Offset = *p.Next
		}
	}
	q.Offset = 0
	for stop, reason := range map[string]string{"03": "outside_barcelona_bounds", "04": "missing_coordinates"} {
		q.StopID = stop
		p, err := Select(t.Context(), root, q, start, end)
		if err != nil || p.Examined != 2 || p.Total != 0 || p.Excluded[reason] != 2 || p.More || len(p.Anchors) != 0 {
			t.Fatal(stop, p, err)
		}
	}
}

func TestRailAnchorValidation(t *testing.T) {
	root, id := anchorFixture(t)
	start := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	check := func(q AnchorRequest, span time.Duration, want string) {
		t.Helper()
		q.ScheduleID = id
		_, err := Select(t.Context(), root, q, start, start.Add(span))
		var e *snapshot.Error
		if !errors.As(err, &e) || e.Code != want {
			t.Errorf("%+v for %v: got %v, want %s", q, span, err, want)
		}
	}
	for _, q := range []AnchorRequest{
		{Mode: "unknown"}, {Mode: "station"}, {Mode: "station", StopID: "P", IncludeStale: true},
		{Mode: "station", StopID: "invalid"}, {Mode: "station", StopID: "P", TripID: "T"},
		{Mode: "scheduled", ServiceDate: "20260229"}, {Mode: "scheduled", ServiceDate: "20261223", CaptureID: "x"},
		{Mode: "scheduled", ServiceDate: "20261223", RouteID: "unknown"},
		{Mode: "position"}, {Mode: "forecast", CaptureID: "x", ServiceDate: "20261223"},
		{Mode: "station", StopID: "P", Offset: -1}, {Mode: "station", StopID: "P", Limit: 21},
	} {
		check(q, time.Hour, "invalid_request")
	}
	for _, span := range []time.Duration{0, -time.Hour, 745*time.Hour + time.Second} {
		check(AnchorRequest{Mode: "station", StopID: "P"}, span, "invalid_request")
	}
	check(AnchorRequest{Mode: "scheduled", ServiceDate: "20261222"}, time.Hour, "outside_coverage")
}

func TestRailAnchorRealtime(t *testing.T) {
	root, id := anchorFixture(t)
	q := AnchorRequest{ScheduleID: id, Mode: "position", CaptureID: "synthetic"}
	fetched := time.Date(2026, 12, 23, 22, 58, 0, 0, time.UTC)
	info := &portals.RTInfo{Service: "FGC", Kind: "vehicle_positions", Threshold: 90, Timestamp: "2026-12-23T22:57:55Z", FetchedAt: fetched.Format(time.RFC3339), Freshness: "within_threshold"}
	feed := portals.Result{Portal: "fgc", Realtime: info}
	read := func(_ context.Context, store, capture string) (portals.Result, error) {
		if store != root || capture != q.CaptureID {
			t.Fatal(store, capture)
		}
		return feed, nil
	}
	start, end := fetched.Add(-2*time.Minute), fetched.Add(5*time.Minute)
	selectRows := func(total int, excluded map[string]int) Selection {
		t.Helper()
		p, err := selectAnchors(t.Context(), root, q, start, end, read)
		if err != nil || p.Examined != len(feed.Rows) || p.Total != total || len(p.Anchors) != total || !maps.Equal(excluded, p.Excluded) {
			t.Fatalf("%+v, error %v, want %d and %v", p, err, total, excluded)
		}
		return p
	}
	for i, stamp := range []string{"2026-12-23T22:56:30Z", "2026-12-23T22:56:29Z", "2026-12-23T22:58:01Z", ""} {
		row := map[string]any{"entity_index": i, "trip_id": "T", "start_date": "20261223", "stop_id": "01", "latitude": 41.37, "longitude": 2.12}
		if stamp != "" {
			row["timestamp"] = stamp
		}
		feed.Rows = append(feed.Rows, row)
	}
	p := selectRows(1, map[string]int{"stale": 1, "unusable_clock": 2})
	a := p.Anchors[0]
	if a.At != "2026-12-23T23:56:30+01:00" || a.Stale || a.Lat != 41.37 || a.Lon != 2.12 || a.Delta != nil || a.EntityIndex == nil || *a.EntityIndex != 0 {
		t.Fatal(a)
	}
	q.IncludeStale = true
	p = selectRows(2, map[string]int{"unusable_clock": 2})
	if !p.Anchors[1].Stale || p.Anchors[0].Stale {
		t.Fatal(p.Anchors)
	}
	for _, freshness := range []string{"unknown", "future"} {
		info.Freshness = freshness
		selectRows(0, map[string]int{"unusable_clock": 4})
	}
	info.Freshness = "stale"
	q.IncludeStale = false
	selectRows(0, map[string]int{"unusable_clock": 2, "stale": 2})

	q.Mode = "forecast"
	if _, err := selectAnchors(t.Context(), root, q, start, end, read); err == nil {
		t.Fatal("position feed accepted for forecasts")
	}
	info.Kind, info.Freshness = "trip_updates", "within_threshold"
	// Only forecasts may fall back to the feed timestamp. The join instant
	// comes from the predicted arrival and the location from the timetable.
	feed.Rows = []map[string]any{
		{"arrival_time": "2026-12-23T23:01:00Z", "arrival_delay_seconds": 120},
		{"arrival_time": "2026-12-23T23:01:00Z", "arrival_delay_seconds": 119},
		{"arrival_time": "2026-12-23T22:58:00Z"},
		{"arrival_time": "2026-12-23T23:03:00Z"},
		{"arrival_time": "2026-12-23T23:01:00Z", "stop_schedule_relationship": "SKIPPED"},
		{"arrival_time": "2026-12-23T23:01:00Z", "schedule_relationship": "CANCELED"},
		{"arrival_time": "2026-12-23T23:01:00Z", "timestamp": "2026-12-23T22:56:29Z"},
	}
	for i, r := range feed.Rows {
		r["entity_index"], r["trip_id"], r["start_date"], r["stop_id"] = i, "T", "20261223", "01"
	}
	p = selectRows(1, map[string]int{"delay_conflict": 1, "past_forecast": 1, "outside_window": 1, "unusable_forecast": 2, "stale": 1})
	a = p.Anchors[0]
	if a.At != "2026-12-24T00:01:00+01:00" || a.Date != "20261223" || a.Lat != 41.3 || a.Lon != 2.05 || a.Delta == nil || *a.Delta != 120 || a.Stale {
		t.Fatal(a)
	}
	info.Service = "other"
	if _, err := selectAnchors(t.Context(), root, q, start, end, read); err == nil {
		t.Fatal("foreign service accepted")
	}
}
