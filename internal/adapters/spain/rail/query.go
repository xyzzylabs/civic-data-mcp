package rail

import (
	"context"
	"fmt"
	"sort"
	"time"
	_ "time/tzdata"
)

const dateLayout = "20060102"

var madrid = func() *time.Location {
	z, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		panic(err)
	}
	return z
}()

// GTFS measures service time from local noon minus twelve elapsed hours.
// Local midnight is not equivalent on daylight saving transition days.
func origin(date string) time.Time {
	t, _ := time.ParseInLocation("20060102 15", date+" 12", madrid)
	return t.Add(-12 * time.Hour)
}
func event(zero time.Time, sec int) string {
	if sec < 0 {
		return ""
	}
	return zero.Add(time.Duration(sec) * time.Second).UTC().Format(time.RFC3339)
}
func clockText(sec int) string {
	if sec < 0 {
		return ""
	}
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}

type Query struct {
	ScheduleID string `json:"schedule_id"`
	Date       string `json:"service_date" jsonschema:"GTFS service date YYYYMMDD in Europe/Madrid."`
	TripID     string `json:"trip_id,omitempty"`
	RouteID    string `json:"route_id,omitempty"`
	StopID     string `json:"stop_id,omitempty" jsonschema:"Exact stop ID or parent station including its platforms."`
	Offset     int    `json:"offset,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

type Planned struct {
	Date         string   `json:"service_date"`
	TripID       string   `json:"trip_id"`
	ServiceID    string   `json:"service_id"`
	Headsign     string   `json:"headsign,omitempty"`
	Train        string   `json:"trip_short_name,omitempty"`
	RouteID      string   `json:"route_id"`
	Route        string   `json:"route_short_name,omitempty"`
	RouteName    string   `json:"route_long_name,omitempty"`
	StopID       string   `json:"stop_id"`
	Station      string   `json:"parent_station,omitempty"`
	Name         string   `json:"stop_name"`
	Lat          *float64 `json:"latitude,omitempty"`
	Lon          *float64 `json:"longitude,omitempty"`
	Sequence     int      `json:"stop_sequence"`
	Arrival      string   `json:"arrival_time,omitempty"`
	Departure    string   `json:"departure_time,omitempty"`
	ArrivalUTC   string   `json:"arrival_utc,omitempty"`
	DepartureUTC string   `json:"departure_utc,omitempty"`
}

func (s *Schedule) planned(date, id string, t *Trip, st StopTime) Planned {
	z := origin(date)
	r := s.Routes[t.RouteID]
	stop := s.Stops[st.StopID]
	return Planned{Date: date, TripID: id, ServiceID: t.ServiceID, Headsign: t.Headsign, Train: t.ShortName, RouteID: t.RouteID, Route: r.ShortName, RouteName: r.LongName, StopID: st.StopID, Station: stop.ParentID, Name: stop.Name, Lat: stop.Lat, Lon: stop.Lon, Sequence: st.Sequence, Arrival: clockText(st.Arrival), Departure: clockText(st.Departure), ArrivalUTC: event(z, st.Arrival), DepartureUTC: event(z, st.Departure)}
}

type Page struct {
	Total int  `json:"total"`
	More  bool `json:"more"`
	Next  *int `json:"next_offset,omitempty"`
}

func (p *Page) include(offset, limit int) bool {
	p.Total++
	if p.More {
		return false
	}
	if p.Total > offset+limit {
		next := offset + limit
		p.More = true
		p.Next = &next
		return false
	}
	return p.Total > offset
}
func pageArgs(offset int, limit *int) error {
	if *limit == 0 {
		*limit = 5
	}
	if offset < 0 || offset > 10000000 || *limit < 1 || *limit > 20 {
		return invalid("expected offset 0..10000000 and limit 1..20")
	}
	return nil
}

type Timetable struct {
	Edition     Edition   `json:"schedule"`
	Date        string    `json:"service_date"`
	InRange     bool      `json:"within_calendar_range"`
	ActiveTrips int       `json:"active_trips"`
	Missing     int       `json:"active_trips_without_stop_times"`
	Rows        []Planned `json:"rows"`
	Page
}

func Read(ctx context.Context, root string, q Query) (Timetable, error) {
	if !validDay(q.Date) {
		return Timetable{}, invalid("expected service_date YYYYMMDD")
	}
	if err := pageArgs(q.Offset, &q.Limit); err != nil {
		return Timetable{}, err
	}
	e, s, err := load(ctx, root, q.ScheduleID)
	if err != nil {
		return Timetable{}, err
	}
	out := Timetable{Edition: e, Date: q.Date, InRange: q.Date >= s.StartDate && q.Date <= s.EndDate, Rows: []Planned{}}
	active := map[string]bool{}
	var keys []string
	for id, t := range s.Trips {
		if q.TripID != "" && id != q.TripID || q.RouteID != "" && q.RouteID != t.RouteID {
			continue
		}
		if _, ok := active[t.ServiceID]; !ok {
			active[t.ServiceID] = s.Active(t.ServiceID, q.Date)
		}
		if active[t.ServiceID] {
			keys = append(keys, id)
		}
	}
	sort.Strings(keys)
	for _, id := range keys {
		if ctx.Err() != nil {
			return Timetable{}, ctx.Err()
		}
		t := s.Trips[id]
		if len(t.Times) == 0 && q.StopID == "" {
			out.Missing++
			out.ActiveTrips++
		}
		seen := false
		for _, st := range t.Times {
			if q.StopID != "" && st.StopID != q.StopID && s.Stops[st.StopID].ParentID != q.StopID {
				continue
			}
			if !seen {
				out.ActiveTrips++
				seen = true
			}
			if out.include(q.Offset, q.Limit) {
				out.Rows = append(out.Rows, s.planned(q.Date, id, t, st))
			}
		}
	}
	return out, nil
}
