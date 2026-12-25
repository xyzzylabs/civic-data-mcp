package rail

import (
	"context"
	"errors"
	"strings"
	"time"
)

type service struct {
	start, end string
	week       [7]bool // Indexed by time.Weekday.
	exceptions map[string]bool
}

// Active resolves a GTFS service date, including journeys continuing into
// the following civil day. A dated exception overrides every weekly rule.
func (s *Schedule) Active(serviceID, date string) bool {
	c := s.services[serviceID]
	if c == nil {
		return false
	}
	if active, ok := c.exceptions[date]; ok {
		return active
	}
	if date < c.start || date > c.end {
		return false
	}
	t, err := time.Parse("20060102", date)
	return err == nil && c.week[t.Weekday()]
}

func validDay(date string) bool {
	t, err := time.Parse("20060102", date)
	return err == nil && t.Year() > 0
}

// The declared calendar range can include days without any departures.
// Ignore removals outside the range and do not infer service from feed_info.
func (s *Schedule) includeDays(start, end string) {
	if s.StartDate == "" || start < s.StartDate {
		s.StartDate = start
	}
	if end > s.EndDate {
		s.EndDate = end
	}
}

func (s *Schedule) calendar(ctx context.Context, files staticFiles) error {
	s.services = make(map[string]*service)
	if files["calendar.txt"] != nil {
		err := files.scan(ctx, "calendar.txt", "service_id monday tuesday wednesday thursday friday saturday sunday start_date end_date", 100000, func(row staticRow) error {
			id, start, end := row.get("service_id"), row.get("start_date"), row.get("end_date")
			if id == "" || s.services[id] != nil || !validDay(start) || !validDay(end) || start > end {
				return errors.New("invalid or duplicate service or date range")
			}
			c := &service{start: start, end: end}
			for i := range c.week {
				switch row.get(strings.ToLower(time.Weekday(i).String())) {
				case "1":
					c.week[i] = true
				case "0":
				default:
					return errors.New("expected a binary weekday flag")
				}
			}
			s.services[id] = c
			s.includeDays(start, end)
			return nil
		})
		if err != nil {
			return err
		}
	}
	if files["calendar_dates.txt"] != nil {
		err := files.scan(ctx, "calendar_dates.txt", "service_id date exception_type", 1000000, func(row staticRow) error {
			id, date, kind := row.get("service_id"), row.get("date"), row.get("exception_type")
			if id == "" || !validDay(date) || (kind != "1" && kind != "2") {
				return errors.New("invalid calendar exception")
			}
			c := s.services[id]
			if c == nil {
				c = &service{}
				s.services[id] = c
			}
			if c.exceptions == nil {
				c.exceptions = make(map[string]bool)
			}
			if _, ok := c.exceptions[date]; ok {
				return errors.New("duplicate service date exception")
			}
			c.exceptions[strings.Clone(date)] = kind == "1"
			if kind == "1" {
				s.includeDays(date, date)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if s.StartDate == "" {
		return errors.New("missing GTFS calendar or service additions")
	}
	return nil
}
