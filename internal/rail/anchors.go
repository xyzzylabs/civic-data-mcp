package rail

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// AnchorRequest chooses a single meaning of time and location for the join.
type AnchorRequest struct {
	Mode         string `json:"mode" jsonschema:"position for observed vehicles, forecast for predicted arrivals, scheduled for timetable stops, station for a historical site window without train events."`
	ScheduleID   string `json:"schedule_id"`
	CaptureID    string `json:"capture_id,omitempty"`
	ServiceDate  string `json:"service_date,omitempty" jsonschema:"Required only for scheduled mode, YYYYMMDD."`
	TripID       string `json:"trip_id,omitempty"`
	StopID       string `json:"stop_id,omitempty" jsonschema:"Exact stop ID or parent station. Required in station mode."`
	RouteID      string `json:"route_id,omitempty"`
	IncludeStale bool   `json:"include_stale,omitempty" jsonschema:"Allow age-flagged positions or forecasts. Keep missing or future clocks excluded."`
	Offset       int    `json:"offset,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}
type Anchor struct {
	At           string  `json:"at"`
	Lat          float64 `json:"lat"`
	Lon          float64 `json:"lon"`
	RouteID      string  `json:"route_id,omitempty"`
	TripID       string  `json:"trip_id,omitempty"`
	StopID       string  `json:"stop_id,omitempty"`
	Parent       string  `json:"parent_station,omitempty"`
	StopName     string  `json:"stop_name,omitempty"`
	Date         string  `json:"service_date,omitempty"`
	DateBasis    string  `json:"date_basis,omitempty"`
	EntityIndex  *int    `json:"entity_index,omitempty"`
	StopSequence *int    `json:"stop_sequence,omitempty"`
	Status       string  `json:"match_status,omitempty"`
	Stale        bool    `json:"stale"`
	Delta        *int64  `json:"arrival_delta_seconds,omitempty"`
}
type Selection struct {
	Schedule Edition         `json:"schedule"`
	Feed     *portals.RTInfo `json:"feed,omitempty"`
	Examined int             `json:"examined"`
	Excluded map[string]int  `json:"excluded"`
	Page
	Anchors []Anchor `json:"-"`
}

// Select returns a stable page in feed order, trip and stop order or elapsed
// hour order. Never use a header clock as a position observation or shift an
// event into a month for which measurements happen to be available.
func Select(ctx context.Context, root string, q AnchorRequest, start, end time.Time) (Selection, error) {
	return selectAnchors(ctx, root, q, start, end, portals.FullRT)
}

func selectAnchors(ctx context.Context, root string, q AnchorRequest, start, end time.Time, read func(context.Context, string, string) (portals.Result, error)) (Selection, error) {
	if err := pageArgs(q.Offset, &q.Limit); err != nil {
		return Selection{}, err
	}
	if !start.Before(end) || end.Sub(start) > 31*24*time.Hour+time.Hour {
		return Selection{}, invalid("invalid GTFS context window")
	}
	switch q.Mode {
	case "station":
		if q.StopID == "" || q.TripID != "" || q.RouteID != "" || q.CaptureID != "" || q.ServiceDate != "" || q.IncludeStale {
			return Selection{}, invalid("station mode requires only a station or stop and a time window")
		}
	case "scheduled":
		if !validDay(q.ServiceDate) || q.CaptureID != "" || q.IncludeStale {
			return Selection{}, invalid("scheduled mode requires a GTFS service_date and no capture")
		}
	case "position", "forecast":
		if q.CaptureID == "" || q.ServiceDate != "" {
			return Selection{}, invalid("realtime mode requires a capture and no service_date override")
		}
	default:
		return Selection{}, invalid("unknown railway context mode")
	}
	e, s, err := load(ctx, root, q.ScheduleID)
	if err != nil {
		return Selection{}, err
	}
	result := Selection{Schedule: e, Excluded: map[string]int{}}
	if _, ok := s.Stops[q.StopID]; q.StopID != "" && !ok {
		return Selection{}, invalid("unknown stop ID in this timetable")
	}
	if _, ok := s.Routes[q.RouteID]; q.RouteID != "" && !ok {
		return Selection{}, invalid("unknown route ID in this timetable")
	}
	add := func(a Anchor, at time.Time, lat, lon *float64) {
		if q.StopID != "" && q.StopID != a.StopID && q.StopID != a.Parent || q.RouteID != "" && q.RouteID != a.RouteID || q.TripID != "" && q.TripID != a.TripID {
			result.Excluded["filter"]++
			return
		}
		if at.IsZero() {
			result.Excluded["missing_time"]++
			return
		}
		if at.Before(start) || !at.Before(end) {
			result.Excluded["outside_window"]++
			return
		}
		if lat == nil || lon == nil {
			result.Excluded["missing_coordinates"]++
			return
		}
		if *lat < 41.3 || *lat > 41.48 || *lon < 2.05 || *lon > 2.25 {
			result.Excluded["outside_barcelona_bounds"]++
			return
		}
		if result.include(q.Offset, q.Limit) {
			a.Lat, a.Lon, a.At = *lat, *lon, at.In(madrid).Format(time.RFC3339)
			result.Anchors = append(result.Anchors, a)
		}
	}
	if q.Mode == "station" {
		st := s.Stops[q.StopID]
		for at := start; at.Before(end); at = at.Add(time.Hour) {
			result.Examined++
			add(Anchor{StopID: q.StopID, Parent: st.ParentID, StopName: st.Name, Status: "site_only"}, at, st.Lat, st.Lon)
		}
		return result, nil
	}
	if q.Mode == "scheduled" {
		if q.ServiceDate < s.StartDate || q.ServiceDate > s.EndDate {
			return Selection{}, problem("outside_coverage", "service day outside this calendar")
		}
		var keys []string
		for id, t := range s.Trips {
			if s.Active(t.ServiceID, q.ServiceDate) {
				keys = append(keys, id)
			}
		}
		sort.Strings(keys)
		zero := origin(q.ServiceDate)
		for _, id := range keys {
			if ctx.Err() != nil {
				return Selection{}, ctx.Err()
			}
			t := s.Trips[id]
			for i := range t.Times {
				v := &t.Times[i]
				result.Examined++
				if v.Arrival < 0 {
					result.Excluded["missing_time"]++
					continue
				}
				st := s.Stops[v.StopID]
				add(Anchor{RouteID: t.RouteID, TripID: id, Date: q.ServiceDate, StopID: v.StopID, Parent: st.ParentID, StopName: st.Name, StopSequence: &v.Sequence, Status: "scheduled_arrival"}, zero.Add(time.Duration(v.Arrival)*time.Second), st.Lat, st.Lon)
			}
		}
		return result, nil
	}
	p, err := read(ctx, root, q.CaptureID)
	if err != nil {
		return Selection{}, err
	}
	info := p.Realtime
	if info == nil || p.Portal != e.Source.Portal || info.Service != e.Source.Service || q.Mode == "position" && info.Kind != "vehicle_positions" || q.Mode == "forecast" && info.Kind != "trip_updates" {
		return Selection{}, invalid("wrong feed kind or publisher service for this context request")
	}
	result.Feed = info
	fetched, _ := time.Parse(time.RFC3339, info.FetchedAt)
	for _, row := range p.Rows {
		if ctx.Err() != nil {
			return Selection{}, ctx.Err()
		}
		result.Examined++
		measured, err := time.Parse(time.RFC3339, str(row, "timestamp"))
		if err != nil && q.Mode == "forecast" && row["timestamp"] == nil {
			measured, err = time.Parse(time.RFC3339, info.Timestamp)
		}
		if err != nil || measured.After(fetched) || info.Freshness == "future" || info.Freshness == "unknown" {
			result.Excluded["unusable_clock"]++
			continue
		}
		stale := info.Freshness == "stale" || fetched.Sub(measured) > time.Duration(info.Threshold)*time.Second
		if stale && !q.IncludeStale {
			result.Excluded["stale"]++
			continue
		}
		m, active := s.link(row, info, "")
		if !active {
			result.Excluded[m.Status]++
			continue
		}
		idx := row["entity_index"].(int)
		stopID := str(row, "stop_id")
		if stopID == "" && m.Planned != nil {
			stopID = m.Planned.StopID
		}
		stop := s.Stops[stopID]
		a := Anchor{RouteID: m.RouteID, TripID: str(row, "trip_id"), Date: m.Date, DateBasis: m.DateBasis, StopID: stopID, Parent: stop.ParentID, StopName: stop.Name, EntityIndex: &idx, Status: m.Status, Stale: stale}
		if m.Planned != nil {
			a.StopSequence = &m.Planned.Sequence
		}
		if q.Mode == "position" {
			lat, ok1 := row["latitude"].(float64)
			lon, ok2 := row["longitude"].(float64)
			if !ok1 || !ok2 {
				result.Excluded["missing_coordinates"]++
				continue
			}
			add(a, measured, &lat, &lon)
			continue
		}
		if m.Conflict {
			result.Excluded["delay_conflict"]++
			continue
		}
		if m.Planned == nil || m.Arrival == nil || strings.TrimSpace(stopID) == "" {
			result.Excluded["unusable_forecast"]++
			continue
		}
		at, err := time.Parse(time.RFC3339, str(row, "arrival_time"))
		if err != nil || !at.After(fetched) {
			result.Excluded["past_forecast"]++
			continue
		}
		a.Delta = m.Arrival
		add(a, at, stop.Lat, stop.Lon)
	}
	return result, nil
}
