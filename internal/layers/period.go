package layers

import (
	"strings"
	"time"
)

// Grain reports the finest defensible alignment for a native record.
// Static references and catalogue entries carry no observation period.
func Grain(kind string) string {
	switch kind {
	case "traffic", "travel", "league":
		return "hour"
	case "city-air", "electricity", "agenda", "culture", "festivals", "festivities", "local", "region", "holidays":
		return "day"
	case "air-summary", "gauge-values", "incidents", "passengers", "vessels":
		return "month"
	case "concerts", "auditoriums", "grec", "merce":
		return "year"
	}
	return ""
}

// Period maps one validated table row to a half-open calendar interval.
// The caller supplies Europe/Madrid and must opt into the local wall-clock
// assumption for traffic and travel. The air-summary month comes from the
// manifest because no field in a summary row contains that information.
func Period(kind string, row []string, loc *time.Location) (start, end time.Time, ok bool) {
	if loc == nil {
		return
	}
	// Offsets are for the registered public projection, including the reduced
	// agenda columns. Missing fields cannot supply a date.
	cell := func(i int) string {
		if i >= len(row) {
			return ""
		}
		return row[i]
	}
	var err error
	switch kind {
	case "traffic", "travel":
		i := 1
		if kind == "travel" {
			i = 2
		}
		return roadHour(cell(i), loc)
	case "league":
		// A published fixture timestamp supplies only its start hour.
		stamp, err := time.Parse("2006-01-02 15:04:05Z", cell(2))
		if err != nil {
			return
		}
		start = stamp.In(loc).Truncate(time.Hour)
		return start, start.Add(time.Hour), true
	case "agenda":
		if strings.TrimSpace(cell(8)) != "" {
			return
		}
		return dateRange(cell(9), cell(10), time.RFC3339, loc)
	case "culture":
		return dateRange(cell(1), cell(2), floatingDateTime, loc)
	case "festivals":
		return dateRange(cell(6), cell(7), "02/01/2006", loc)
	case "festivities":
		return dateRange(cell(5), cell(6), "02/01/2006", loc)
	case "holidays":
		// RFC 5545 all-day DTEND already denotes the next exclusive date.
		start, err = time.ParseInLocation("20060102", cell(0), loc)
		if err != nil {
			return
		}
		end, err = time.ParseInLocation("20060102", cell(1), loc)
		return start, end, err == nil && end.After(start)
	case "region", "local":
		return dateRange(cell(1), "", floatingDateTime, loc)
	case "city-air":
		// H01..H24 slot basis and flags are not independently established.
		start, err = time.ParseInLocation("2006-1-2", cell(6)+"-"+cell(7)+"-"+cell(8), loc)
	case "electricity":
		// The publisher reports both time bands and an unspecified band.
		start, err = time.ParseInLocation(time.DateOnly, cell(1), loc)
	case "gauge-values", "incidents", "passengers", "vessels":
		switch kind {
		case "gauge-values":
			start, err = time.ParseInLocation("2006-1", cell(0)+"-"+strings.TrimSpace(cell(2)), loc)
		case "incidents":
			start, err = time.ParseInLocation("2006-1", cell(6)+"-"+strings.TrimSpace(cell(7)), loc)
		default:
			start, err = time.ParseInLocation("200601", cell(1), loc)
		}
		if err != nil {
			return
		}
		return start, start.AddDate(0, 1, 0), true
	case "concerts", "auditoriums", "grec", "merce":
		year := cell(0)
		if kind == "merce" {
			year = cell(1)
		}
		start, err = time.ParseInLocation("2006", year, loc)
		if err != nil {
			return
		}
		return start, start.AddDate(1, 0, 0), true
	default:
		return
	}
	if err != nil {
		return
	}
	return start, start.AddDate(0, 0, 1), true
}

const floatingDateTime = "2006-01-02T15:04:05"

// An event range describes listed calendar dates only. Ignore time-of-day
// placeholders and free-text schedules. Include the named last date, and
// keep only the listed start day when the end is absent.
func dateRange(first, last, layout string, loc *time.Location) (start, end time.Time, ok bool) {
	parse := func(s string) (time.Time, error) {
		t, err := time.ParseInLocation(layout, s, loc)
		if err != nil {
			return time.Time{}, err
		}
		y, m, d := t.In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, loc), nil
	}
	start, err := parse(first)
	if err != nil {
		return
	}
	end = start
	if last != "" {
		end, err = parse(last)
		if err != nil || end.Before(start) {
			return
		}
	}
	return start, end.AddDate(0, 0, 1), true
}

// Madrid's present-day transitions skip or repeat a full local hour.
// Parse the timestamp once, then reject normalization of a missing hour
// or either possible instant of a repeated hour without an explicit offset.
func roadHour(s string, loc *time.Location) (start, end time.Time, ok bool) {
	if len(s) != 14 {
		return
	}
	t, err := time.ParseInLocation("20060102150405", s, loc)
	if err != nil {
		return
	}
	h := int(s[8]-'0')*10 + int(s[9]-'0')
	start = t.Truncate(time.Hour)
	end = start.Add(time.Hour)
	if start.Hour() != h || end.Hour() == h || start.Add(-time.Hour).Hour() == h {
		return time.Time{}, time.Time{}, false
	}
	return start, end, true
}
