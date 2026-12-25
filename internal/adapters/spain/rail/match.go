package rail

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type MatchRequest struct {
	ScheduleID    string `json:"schedule_id"`
	CaptureID     string `json:"capture_id"`
	ServiceDate   string `json:"service_date,omitempty" jsonschema:"Fallback service day YYYYMMDD for missing start_date. Explicit feed dates always win."`
	TripID        string `json:"trip_id,omitempty"`
	StopID        string `json:"stop_id,omitempty" jsonschema:"Exact realtime stop identifier."`
	Status        string `json:"status,omitempty"`
	ConflictsOnly bool   `json:"conflicts_only,omitempty"`
	Offset        int    `json:"offset,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

type MatchRow struct {
	Status    string         `json:"status"`
	Realtime  map[string]any `json:"realtime"`
	Date      string         `json:"service_date,omitempty"`
	DateBasis string         `json:"date_basis,omitempty"`
	RouteID   string         `json:"route_id,omitempty"`
	Route     string         `json:"route_short_name,omitempty"`
	StopName  string         `json:"stop_name,omitempty"`
	Planned   *Planned       `json:"planned,omitempty"`
	Arrival   *int64         `json:"arrival_delta_seconds,omitempty"`
	Departure *int64         `json:"departure_delta_seconds,omitempty"`
	Conflict  bool           `json:"delay_conflict"`
}
type Summary struct {
	Rows        int            `json:"rows"`
	Entities    int            `json:"entities"`
	ActiveTrips int            `json:"active_trip_rows"`
	Status      map[string]int `json:"status"`
	Canceled    int            `json:"canceled_entities"`
	Skipped     int            `json:"skipped_stops"`
	Arrivals    int            `json:"comparable_arrivals"`
	Departures  int            `json:"comparable_departures"`
	Conflicts   int            `json:"delay_conflicts"`
}
type Matches struct {
	Schedule  Edition         `json:"schedule"`
	CaptureID string          `json:"capture_id"`
	Feed      *portals.RTInfo `json:"feed"`
	Summary   Summary         `json:"summary"`
	Rows      []MatchRow      `json:"rows"`
	Page
	Note string `json:"note"`
}

func str(row map[string]any, k string) string { v, _ := row[k].(string); return v }

// Resolve service day separately from the wall date of a stop event.
// Where two active instances could straddle midnight, require a caller
// choice unless only one scheduled interval contains the reference time.
func (s *Schedule) resolve(t *Trip, row map[string]any, header, fallback string) (string, string) {
	if d := str(row, "start_date"); d != "" {
		return d, "start_date"
	}
	if fallback != "" {
		return fallback, "requested"
	}
	instant, basis := str(row, "timestamp"), "observation"
	if instant == "" {
		instant, basis = header, "feed_header"
	}
	ref, err := time.Parse(time.RFC3339, instant)
	if err != nil {
		return "", "unknown"
	}
	ref = ref.In(madrid)
	today := ref.Format(dateLayout)
	first, last := -1, -1
	for _, st := range t.Times {
		for _, sec := range []int{st.Arrival, st.Departure} {
			if sec >= 0 && (first < 0 || sec < first) {
				first = sec
			}
			last = max(last, sec)
		}
	}
	if last < 86400 && ref.Hour() > 1 && ref.Hour() < 23 {
		return today, basis
	}
	var candidates, inside []string
	for i := -1; i <= max(1, last/86400+1); i++ {
		day := ref.AddDate(0, 0, -i).Format(dateLayout)
		if !s.Active(t.ServiceID, day) {
			continue
		}
		elapsed := int(ref.Sub(origin(day)).Seconds())
		if i > 0 && elapsed > last || i < 0 && (first < 0 || elapsed < first || elapsed > last) {
			continue
		}
		candidates = append(candidates, day)
		if first >= 0 && elapsed >= first && elapsed <= last {
			inside = append(inside, day)
		}
	}
	if len(inside) == 1 {
		return inside[0], basis
	}
	if len(candidates) > 1 {
		return "", "ambiguous"
	}
	if len(candidates) == 1 {
		return candidates[0], basis
	}
	return today, basis
}

// A published sequence is authoritative. A station may have several platforms
// or be visited more than once. Reject ties instead of picking the closest time.
func (s *Schedule) lookup(t *Trip, row map[string]any) (StopTime, string) {
	id := str(row, "stop_id")
	seq, hasSeq := row["stop_sequence"].(int)
	if id == "" && !hasSeq {
		return StopTime{}, "trip_only"
	}
	if len(t.Times) == 0 {
		return StopTime{}, "no_stop_times"
	}
	var best StopTime
	rank, status, count := 0, "stop_not_on_trip", 0
	if hasSeq {
		status = "sequence_conflict"
	}
	for _, st := range t.Times {
		if hasSeq && st.Sequence != seq {
			continue
		}
		r, kind := 0, ""
		switch {
		case id == "":
			r, kind = 3, "sequence_only"
		case st.StopID == id:
			r, kind = 3, "exact_stop"
		case s.Stops[st.StopID].ParentID == id:
			r, kind = 2, "parent_station"
		case s.Stops[id].ParentID != "" && s.Stops[st.StopID].ParentID == s.Stops[id].ParentID:
			r, kind = 1, "other_platform"
		default:
			continue
		}
		if r > rank {
			rank, status, count, best = r, kind, 1, st
		} else if r == rank {
			count++
		}
	}
	if count > 1 {
		return StopTime{}, "ambiguous_stop"
	}
	return best, status
}

func delta(row map[string]any, name, planned string) (*int64, bool) {
	forecast, err := time.Parse(time.RFC3339, str(row, name+"_time"))
	if err != nil {
		return nil, false
	}
	schedule, err := time.Parse(time.RFC3339, planned)
	if err != nil {
		return nil, false
	}
	d := forecast.Unix() - schedule.Unix()
	reported, ok := row[name+"_delay_seconds"].(int)
	return &d, ok && d != int64(reported)
}

func (s *Schedule) link(row map[string]any, info *portals.RTInfo, day string) (MatchRow, bool) {
	m := MatchRow{Realtime: row}
	id, route, stop := str(row, "trip_id"), str(row, "route_id"), str(row, "stop_id")
	if st, known := s.Stops[stop]; known {
		m.StopName = st.Name
	}
	if id == "" {
		_, routeExists := s.Routes[route]
		switch {
		case info.Kind != "alerts":
			m.Status = "missing_trip"
		case stop != "" && m.StopName == "":
			m.Status = "unknown_stop"
		case route != "" && !routeExists:
			m.Status = "unknown_route"
		case stop != "" && route != "":
			m.Status = "route_and_stop"
			m.RouteID = route
		case stop != "":
			m.Status = "station_only"
		case route != "":
			m.Status = "route_only"
			m.RouteID = route
		default:
			m.Status = "unscoped"
		}
		m.Route = s.Routes[m.RouteID].ShortName
		return m, false
	}
	t := s.Trips[id]
	if t == nil {
		m.Status = "unknown_trip"
		return m, false
	}
	m.RouteID, m.Route = t.RouteID, s.Routes[t.RouteID].ShortName
	if r := str(row, "trip_route_id"); (r != "" && r != t.RouteID) || (route != "" && route != t.RouteID) {
		m.Status = "route_conflict"
		return m, false
	}
	for _, k := range []string{"direction_id", "trip_direction_id"} {
		if d, ok := row[k].(int); ok && t.DirectionID != "" && strconv.Itoa(d) != t.DirectionID {
			m.Status = "direction_conflict"
			return m, false
		}
	}
	switch str(row, "schedule_relationship") {
	case "ADDED", "UNSCHEDULED", "DUPLICATED", "REPLACEMENT", "NEW":
		m.Status = "non_scheduled_instance"
		return m, false
	}
	m.Date, m.DateBasis = s.resolve(t, row, info.Timestamp, day)
	if !validDay(m.Date) {
		m.Status = "unresolved_date"
		return m, false
	}
	if !s.Active(t.ServiceID, m.Date) {
		m.Status = "inactive_trip"
		return m, false
	}
	if start := str(row, "start_time"); start != "" && len(t.Times) > 0 {
		sec, ok := staticClock(start)
		if !ok || t.Times[0].Departure >= 0 && t.Times[0].Departure != sec {
			m.Status = "start_time_conflict"
			return m, false
		}
	}
	st, status := s.lookup(t, row)
	m.Status = status
	if st.StopID != "" {
		p := s.planned(m.Date, id, t, st)
		m.Planned = &p
		if info.Kind == "trip_updates" && str(row, "schedule_relationship") != "CANCELED" && str(row, "schedule_relationship") != "DELETED" && str(row, "stop_schedule_relationship") != "SKIPPED" && str(row, "stop_schedule_relationship") != "NO_DATA" {
			var a, d bool
			m.Arrival, a = delta(row, "arrival", p.ArrivalUTC)
			m.Departure, d = delta(row, "departure", p.DepartureUTC)
			m.Conflict = a || d
		}
	}
	return m, true
}

func analyze(ctx context.Context, e Edition, s *Schedule, feed portals.Result, q MatchRequest) (Matches, error) {
	info := feed.Realtime
	if info == nil || feed.Portal != e.Source.Portal || info.Service != e.Source.Service && !(feed.Portal == "renfe" && info.Kind == "alerts" && info.Service == "Renfe") {
		return Matches{}, invalid("capture and schedule must describe the same publisher service")
	}
	if err := pageArgs(q.Offset, &q.Limit); err != nil {
		return Matches{}, err
	}
	if q.ServiceDate != "" && !validDay(q.ServiceDate) {
		return Matches{}, invalid("expected service_date YYYYMMDD")
	}
	out := Matches{Schedule: e, CaptureID: feed.CaptureID, Feed: info, Rows: []MatchRow{}, Summary: Summary{Rows: len(feed.Rows), Entities: info.Entities, Status: map[string]int{}}, Note: "Summary covers the entire capture before filters. Deltas compare feed event times to the schedule. They may be predictions. Check freshness, date_basis, platform differences and delay_conflict. Alert selectors only identify references in this schedule."}
	sum := &out.Summary
	canceled := map[int]bool{}
	for _, row := range feed.Rows {
		if ctx.Err() != nil {
			return Matches{}, ctx.Err()
		}
		m, active := s.link(row, info, q.ServiceDate)
		sum.Status[m.Status]++
		if active {
			sum.ActiveTrips++
		}
		if str(row, "schedule_relationship") == "CANCELED" {
			index, _ := row["entity_index"].(int)
			canceled[index] = true
		}
		if str(row, "stop_schedule_relationship") == "SKIPPED" {
			sum.Skipped++
		}
		if m.Arrival != nil {
			sum.Arrivals++
		}
		if m.Departure != nil {
			sum.Departures++
		}
		if m.Conflict {
			sum.Conflicts++
		}
		if q.TripID != "" && q.TripID != str(row, "trip_id") || q.StopID != "" && q.StopID != str(row, "stop_id") || q.Status != "" && m.Status != q.Status || q.ConflictsOnly && !m.Conflict {
			continue
		}
		if out.include(q.Offset, q.Limit) {
			out.Rows = append(out.Rows, m)
		}
	}
	sum.Canceled = len(canceled)
	if b, err := json.Marshal(out); err != nil || len(b) > 512<<10 {
		return Matches{}, problem("budget_exceeded", "reduce the GTFS match page size")
	}
	return out, nil
}

func Match(ctx context.Context, root string, q MatchRequest) (Matches, error) {
	feed, err := portals.FullRT(ctx, root, q.CaptureID)
	if err != nil {
		return Matches{}, err
	}
	e, s, err := load(ctx, root, q.ScheduleID)
	if err != nil {
		return Matches{}, err
	}
	return analyze(ctx, e, s, feed, q)
}
