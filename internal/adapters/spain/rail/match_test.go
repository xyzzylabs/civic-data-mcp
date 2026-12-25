package rail

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestRailClocks(t *testing.T) {
	for _, tc := range []struct {
		day     string
		seconds int
		utc     string
	}{
		{"20250330", 1800, "2025-03-29T22:30:00Z"},
		{"20251026", 1800, "2025-10-25T23:30:00Z"},
		{"20261223", 87000, "2026-12-23T23:10:00Z"},
	} {
		if got := event(origin(tc.day), tc.seconds); got != tc.utc {
			t.Fatal(got)
		}
	}
	s := Schedule{services: map[string]*service{"S": {exceptions: map[string]bool{"20250330": true, "20261223": true, "20261224": true}}}}
	trip := &Trip{ServiceID: "S", Times: []StopTime{{Arrival: 1800, Departure: 1900}}}
	if date, _ := s.resolve(trip, nil, "2025-03-29T22:30:00Z", ""); date != "20250330" {
		t.Fatal(date)
	}
	trip.Times = []StopTime{{Arrival: 86390, Departure: 87060}}
	if date, _ := s.resolve(trip, nil, "2026-12-23T23:10:00Z", ""); date != "20261223" {
		t.Fatal(date)
	}
	if date, basis := s.resolve(trip, map[string]any{"start_date": "20261224"}, "", "20261223"); date != "20261224" || basis != "start_date" {
		t.Fatal(date, basis)
	}
}

func TestRailMatchBoundaries(t *testing.T) {
	s, err := parseSchedule(t.Context(), testStaticArchive(t, testStaticFiles()))
	if err != nil {
		t.Fatal(err)
	}
	s.Stops["03"] = Stop{ParentID: "P", Name: "Three"}
	meta := &portals.RTInfo{Kind: "trip_updates", Service: "FGC", Timestamp: "2026-12-23T22:58:00Z"}
	for _, tc := range []struct {
		row  map[string]any
		want string
	}{
		{map[string]any{"stop_id": "01"}, "exact_stop"},
		{map[string]any{"stop_id": "P"}, "parent_station"},
		{map[string]any{"stop_id": "03"}, "other_platform"},
		{map[string]any{"stop_id": "01", "stop_sequence": 2}, "sequence_conflict"},
		{map[string]any{"stop_sequence": 2}, "sequence_only"},
		{map[string]any{"stop_id": "Z"}, "stop_not_on_trip"},
		{map[string]any{"schedule_relationship": "CANCELED"}, "trip_only"},
		{map[string]any{"route_id": "wrong"}, "route_conflict"},
		{map[string]any{"start_date": "20261230"}, "inactive_trip"},
		{map[string]any{"start_time": "02:00:00"}, "start_time_conflict"},
		{map[string]any{"start_date": "bad"}, "unresolved_date"},
		{map[string]any{"schedule_relationship": "ADDED"}, "non_scheduled_instance"},
	} {
		tc.row["trip_id"] = "T"
		r, _ := s.link(tc.row, meta, "")
		if r.Status != tc.want || r.Arrival != nil {
			t.Fatal(tc.want, r)
		}
	}
	row := map[string]any{"trip_id": "T", "stop_id": "02", "arrival_time": "2026-12-23T23:10:00Z", "arrival_delay_seconds": 7}
	r, _ := s.link(row, meta, "")
	if r.Arrival == nil || *r.Arrival != 0 || !r.Conflict || r.Departure != nil {
		t.Fatal(r)
	}
	row["stop_schedule_relationship"] = "SKIPPED"
	if r, _ := s.link(row, meta, ""); r.Arrival != nil || r.Conflict {
		t.Fatal(r)
	}
	s.Trips["T"].Times = append(s.Trips["T"].Times, StopTime{StopID: "02", Sequence: 3, Arrival: 87150, Departure: 87155})
	if r, _ := s.link(row, meta, ""); r.Status != "ambiguous_stop" || r.Planned != nil {
		t.Fatal(r)
	}
	if _, err := analyze(t.Context(), Edition{Source: registry[2]}, s, portals.Result{Portal: "fgc", Realtime: meta}, MatchRequest{}); err == nil {
		t.Fatal("cross-operator match")
	}
}

func TestRailStore(t *testing.T) {
	dir := t.TempDir()
	data := testStaticArchive(t, testStaticFiles())
	q := PrepareRequest{"fgc", strings.Repeat("0", 64)}
	if _, err := install(t.Context(), dir, q, "2026-12-23T20:00:00Z", data); err == nil {
		t.Fatal("wrong pin")
	}
	q.SHA256 = snapshot.Hash(data)
	e, err := install(t.Context(), dir, q, "2026-12-23T20:00:00Z", data)
	if err != nil {
		t.Fatal(err)
	}
	page, err := Read(t.Context(), dir, Query{ScheduleID: e.ID, Date: "20261223", StopID: "P"})
	if err != nil || page.Total != 1 || page.Rows[0].StopID != "01" {
		t.Fatal(page, err)
	}
	fail := Collector(func(context.Context, string, portals.Request) (portals.Result, error) {
		return portals.Result{}, problem("fetch_failed", "unavailable")
	})
	batch, err := fail(t.Context(), dir, Collection{[]string{e.ID}})
	if err != nil || len(batch.Failures) != 3 || len(batch.Entries) != 0 {
		t.Fatal(batch, err)
	}
	if _, err := fail(t.Context(), dir, Collection{[]string{e.ID, e.ID}}); err == nil {
		t.Fatal("duplicate service")
	}
	for _, q := range []HistoryRequest{{Kind: "bad"}, {From: "2025"}, {From: "2026-01-02T10:00:00Z", Until: "2026-01-02T10:00:00Z"}} {
		if _, err := History(t.Context(), dir, q); err == nil {
			t.Fatal(q)
		}
	}
	path := filepath.Join(dir, archives, e.SHA256+".zip")
	if os.Chmod(path, 0600) != nil || os.WriteFile(path, []byte("bad"), 0600) != nil {
		t.Fatal("fixture setup")
	}
	if _, err := Read(t.Context(), dir, Query{ScheduleID: e.ID, Date: "20261223"}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal("cache hid modified archive", err)
	}
}

func TestRailRealHistory(t *testing.T) {
	audit := os.Getenv("CIVIC_RAIL_AUDIT")
	if audit == "" {
		t.Skip("set CIVIC_RAIL_AUDIT to the verified operator directory")
	}
	root := filepath.Join(audit, "store")
	h, err := History(t.Context(), root, HistoryRequest{Kind: "trip_updates", Source: "fgc", TripID: "625cdae3027430|622dc7ea02", StopID: "MG2", Limit: 1})
	if err != nil || h.Total < 2 || !h.More || len(h.Entries) != 1 || *h.Entries[0].Hits != 1 || *h.Entries[0].First.Arrival != 142 {
		t.Fatal(h, err)
	}
	filtered, err := History(t.Context(), root, HistoryRequest{Kind: "trip_updates", Source: "fgc", From: h.First, Until: h.Last, Distinct: true})
	if err != nil || filtered.Total != filtered.Distinct || filtered.Observations != h.Observations-1 {
		t.Fatal(filtered, err)
	}
	entry := h.Entries[0]
	tmp := t.TempDir()
	for _, part := range []string{editions, archives, observations} {
		if err := os.Mkdir(filepath.Join(tmp, part), 0700); err != nil {
			t.Fatal(err)
		}
	}
	e, err := describe(root, entry.ScheduleID)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{filepath.Join(editions, e.ID+".json"), filepath.Join(archives, e.SHA256+".zip")} {
		raw, err := os.ReadFile(filepath.Join(root, part))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, part), raw, 0400); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := portals.CopyCapture(t.Context(), root, tmp, entry.CaptureID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := Index(tmp, IndexRequest{entry.ScheduleID, entry.CaptureID})
		if err != nil || got.ID != entry.ID {
			t.Fatal(got, err)
		}
	}
	if one, err := History(t.Context(), tmp, HistoryRequest{}); err != nil || one.Total != 1 {
		t.Fatal(one, err)
	}
	path := filepath.Join(tmp, observations, entry.ID+".json")
	if os.Chmod(path, 0600) != nil || os.WriteFile(path, []byte("{}"), 0600) != nil {
		t.Fatal("fixture setup")
	}
	if _, err := History(t.Context(), tmp, HistoryRequest{}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal("modified history", err)
	}
}
