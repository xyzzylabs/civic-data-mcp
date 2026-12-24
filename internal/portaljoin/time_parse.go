package portaljoin

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// A calendar label is distinct from an instant. Wall-clock components are
// held in UTC until the caller supplies the source's local time convention.
type timeValue struct {
	t      time.Time
	grain  string
	offset bool
}

func timeText(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case json.Number:
		return x.String()
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func timeDigits(s string, min, max int) (int, bool) {
	if len(s) < min || len(s) > max {
		return 0, false
	}
	for i := range s {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

var timeMonthWords = map[string]time.Month{
	"gener": 1, "enero": 1, "january": 1, "gen": 1, "ene": 1, "jan": 1,
	"febrer": 2, "febrero": 2, "february": 2, "feb": 2,
	"marc": 3, "marzo": 3, "march": 3, "mar": 3,
	"abril": 4, "april": 4, "abr": 4, "apr": 4,
	"maig": 5, "mayo": 5, "may": 5,
	"juny": 6, "junio": 6, "june": 6, "jun": 6,
	"juliol": 7, "julio": 7, "july": 7, "jul": 7,
	"agost": 8, "agosto": 8, "august": 8, "ago": 8, "aug": 8,
	"setembre": 9, "septiembre": 9, "septembre": 9, "setiembre": 9, "september": 9, "sep": 9, "set": 9,
	"octubre": 10, "october": 10, "oct": 10,
	"novembre": 11, "noviembre": 11, "november": 11, "nov": 11,
	"desembre": 12, "diciembre": 12, "december": 12, "des": 12, "dic": 12, "dec": 12,
}

func timeMonth(s string) time.Month {
	if n, ok := timeDigits(s, 1, 2); ok && n >= 1 && n <= 12 {
		return time.Month(n)
	}
	return timeMonthWords[catalog.Normalize(s)]
}

// Reject out-of-range offsets accepted by time.Parse and ambiguous -00:00.
var timeSuffix = regexp.MustCompile(`^([0-9]{2}:[0-9]{2}(:[0-9]{2}(\.[0-9]{1,9})?)?)(Z|[+-]([01][0-9]):[0-5][0-9])?$`)

func timeWithClock(d time.Time, s string) (timeValue, bool) {
	if n, ok := timeDigits(s, 1, 2); ok && n < 24 {
		return timeValue{t: d.Add(time.Duration(n) * time.Hour), grain: "hour"}, true
	}
	m := timeSuffix.FindStringSubmatch(s)
	if m == nil {
		return timeValue{}, false
	}
	clock := m[1]
	if len(clock) == 5 {
		clock += ":00"
	}
	zone := m[4]
	if zone == "-00:00" || len(zone) > 1 && zone[1:] > "14:00" {
		return timeValue{}, false
	}
	if zone == "" {
		zone = "Z"
	}
	t, err := time.Parse(time.RFC3339, d.Format(time.DateOnly)+"T"+clock+zone)
	if err != nil {
		return timeValue{}, false
	}
	return timeValue{t: t, grain: "hour", offset: m[4] != ""}, true
}

func timeWallHour(t time.Time, loc *time.Location) (time.Time, bool) {
	if loc == nil {
		return time.Time{}, false
	}
	y, m, d := t.Date()
	h, mi, s := t.Clock()
	wall := time.Date(y, m, d, h, mi, s, t.Nanosecond(), loc)
	same := func(u time.Time) bool {
		yy, mm, dd := u.Date()
		return yy == y && mm == m && dd == d && u.Hour() == h && u.Minute() == mi && u.Second() == s
	}
	// Europe/Madrid daylight transitions skip or repeat a whole hour.
	if !same(wall) || same(wall.Add(time.Hour)) || same(wall.Add(-time.Hour)) {
		return time.Time{}, false
	}
	return wall, true
}

func timeCalendar(y int, m time.Month, d int, grain string) (timeValue, bool) {
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	yy, mm, dd := t.Date()
	return timeValue{t: t, grain: grain}, y > 0 && y == yy && m == mm && d == dd
}

// Parse ISO dates, compact calendar labels and Catalan/Spanish day-first
// calendar exports. A slash date always requires explicit field selection.
func timeLabel(s string) (timeValue, bool) {
	if y, ok := timeDigits(s, 4, 4); ok {
		return timeCalendar(y, 1, 1, "year")
	}
	if _, ok := timeDigits(s, 6, 6); ok {
		s = s[:4] + "-" + s[4:]
	}
	if _, ok := timeDigits(s, 8, 8); ok {
		s = s[:4] + "-" + s[4:6] + "-" + s[6:]
	}
	if len(s) == 7 {
		t, err := time.Parse("2006-01", s)
		return timeValue{t: t, grain: "month"}, err == nil && t.Year() > 0
	}
	label, clock, hasClock := s, "", false
	if cut := strings.IndexAny(s, "T "); cut >= 0 {
		label, clock, hasClock = s[:cut], s[cut+1:], true
	}
	layout := time.DateOnly
	if strings.Contains(label, "/") {
		layout = "2/1/2006"
	}
	d, err := time.Parse(layout, label)
	if err != nil || d.Year() == 0 {
		return timeValue{}, false
	}
	if hasClock {
		if len(clock) < 5 {
			return timeValue{}, false
		}
		return timeWithClock(d, clock)
	}
	return timeValue{t: d, grain: "day"}, true
}

// YYYY + month [+ day [+ clock]], or date + clock. No incomplete row is
// padded with a calendar component or assigned a default observation hour.
func timeParts(values []string) (timeValue, bool) {
	v, ok := timeLabel(values[0])
	if !ok || len(values) == 1 {
		return v, ok
	}
	if len(values) == 2 && (v.grain == "day" || v.grain == "hour" && !v.offset && v.t.Equal(v.t.Truncate(24*time.Hour))) {
		return timeWithClock(v.t, values[1])
	}
	if v.grain != "year" {
		return timeValue{}, false
	}
	m := timeMonth(values[1])
	if len(values) == 2 {
		return timeCalendar(v.t.Year(), m, 1, "month")
	}
	d, ok := timeDigits(values[2], 1, 2)
	if !ok {
		return timeValue{}, false
	}
	v, ok = timeCalendar(v.t.Year(), m, d, "day")
	if !ok || len(values) == 3 {
		return v, ok
	}
	return timeWithClock(v.t, values[3])
}

func timeRow(row Row, fields []string) (timeValue, string) {
	if len(fields) == 0 || len(fields) > 4 {
		return timeValue{}, "invalid"
	}
	var values [4]string
	for i, name := range fields {
		cell := row[name]
		text := timeText(cell)
		_, isString := cell.(string)
		if cell == nil || isString && text == "" {
			return timeValue{}, "missing"
		}
		if text == "" || len(text) > 64 {
			return timeValue{}, "invalid"
		}
		values[i] = text
	}
	// Field names distinguish a year + month from a date + hour.
	if len(fields) > 1 || len(values[0]) != 4 {
		isYear := timeRole(Field{Name: fields[0]}) == "year"
		if isYear != (len(values[0]) == 4) {
			return timeValue{}, "invalid"
		}
	}
	v, ok := timeParts(values[:len(fields)])
	if !ok {
		return timeValue{}, "invalid"
	}
	return v, ""
}

func parseTime(row Row, c Candidate, loc *time.Location) (Stamp, string) {
	v, why := timeRow(row, c.Fields)
	if why != "" {
		return Stamp{}, why
	}
	if v.grain == "hour" {
		if v.offset {
			v.t = v.t.In(loc)
		} else if c.Kind == "day" && v.t.Equal(v.t.Truncate(24*time.Hour)) {
			v.grain = "day"
		} else {
			wall, ok := timeWallHour(v.t, loc)
			if !ok {
				return Stamp{}, "invalid"
			}
			v.t = wall
		}
	}
	if v.grain != "hour" {
		v.t = time.Date(v.t.Year(), v.t.Month(), v.t.Day(), 0, 0, 0, 0, loc)
	}
	return Stamp{At: v.t, Grain: v.grain}, ""
}
