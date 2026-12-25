package analytics

import (
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // Standalone providers cannot rely on system zone files.
)

// Calendar values cover complete periods. A timestamp represents one
// instant. A wall clock without a documented zone is never guessed.
type timestamp struct {
	start, end time.Time
}
type clock struct {
	zone  *time.Location
	local bool
}

func newClock(name string) (clock, error) {
	switch name {
	case "":
		return clock{zone: time.UTC}, nil
	case "UTC", "Europe/Madrid":
		zone, err := time.LoadLocation(name)
		if err == nil {
			return clock{zone: zone, local: true}, nil
		}
	}
	return clock{}, invalid("timezone must be UTC or Europe/Madrid")
}

var iso = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[T ][0-9]{2}:[0-9]{2}:[0-9]{2}([.][0-9]{1,9})?(Z|[+-]([01][0-9]):[0-5][0-9])?$`)

func (c clock) parse(text string) (timestamp, bool) {
	s := strings.TrimSpace(text)
	if len(s) < 4 || len(s) > 35 {
		return timestamp{}, false
	}
	var t time.Time
	var err error
	layout, grain := "", ""
	switch len(s) {
	case 4:
		layout, grain = "2006", "year"
	case 7:
		layout, grain = "2006-01", "month"
	case 10:
		layout, grain = time.DateOnly, "day"
	case 14:
		layout = "20060102150405"
	default:
		if !iso.MatchString(s) {
			return timestamp{}, false
		}
		if s[10] == ' ' {
			s = s[:10] + "T" + s[11:]
		}
		zone := s[len(s)-6:]
		if strings.HasSuffix(s, "Z") || zone[0] == '+' || zone[0] == '-' {
			if zone == "-00:00" || !strings.HasSuffix(s, "Z") && zone[1:] > "14:00" {
				return timestamp{}, false
			}
			t, err = time.Parse(time.RFC3339Nano, s)
			if err != nil {
				return timestamp{}, false
			}
			t = t.In(c.zone)
			return timestamp{t, t}, t.Year() > 0 && t.Year() < 10000
		}
		layout = "2006-01-02T15:04:05"
	}
	if grain == "" && !c.local {
		return timestamp{}, false
	}
	t, err = time.ParseInLocation(layout, s, c.zone)
	if err != nil || t.Year() < 1 {
		return timestamp{}, false
	}
	if grain != "" {
		return timestamp{t, next(t, grain)}, true
	}
	if c.zone != time.UTC {
		// Reject both missing and repeated local times. A numeric offset resolves
		// the repeated hour. ZoneBounds handles historical non-hour transitions.
		wall, err := time.Parse(layout, s)
		if err != nil {
			return timestamp{}, false
		}
		_, offset := t.Zone()
		if !t.UTC().Add(time.Duration(offset) * time.Second).Equal(wall) {
			return timestamp{}, false
		}
		before, after := t.ZoneBounds()
		for _, side := range []time.Time{before.Add(-time.Second), after} {
			_, other := side.In(c.zone).Zone()
			alternative := t.Add(time.Duration(offset-other) * time.Second)
			_, actual := alternative.Zone()
			if other != offset && other == actual {
				return timestamp{}, false
			}
		}
	}
	return timestamp{t, t}, true
}
func (c clock) window(w Window) (interval, error) {
	l, ok := c.parse(w.Start)
	h, good := c.parse(w.End)
	if !ok || !good || !l.start.Before(h.start) {
		return interval{}, invalid("expected increasing calendar dates or timestamp bounds with an explicit clock")
	}
	return interval{l.start, h.start}, nil
}

func floor(t time.Time, grain string) time.Time {
	y, m, d := t.Date()
	switch grain {
	case "hour":
		return t.Add(-time.Duration(t.Minute())*time.Minute - time.Duration(t.Second())*time.Second - time.Duration(t.Nanosecond()))
	case "day":
		return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
	case "month":
		return time.Date(y, m, 1, 0, 0, 0, 0, t.Location())
	default:
		return time.Date(y, 1, 1, 0, 0, 0, 0, t.Location())
	}
}
func next(t time.Time, grain string) time.Time {
	switch grain {
	case "hour":
		return t.Add(time.Hour)
	case "day":
		return t.AddDate(0, 0, 1)
	case "month":
		return t.AddDate(0, 1, 0)
	default:
		return t.AddDate(1, 0, 0)
	}
}
func period(t time.Time, grain string) string {
	switch grain {
	case "hour":
		return t.Format(time.RFC3339)
	case "day":
		return t.Format(time.DateOnly)
	case "month":
		return t.Format("2006-01")
	default:
		return t.Format("2006")
	}
}
