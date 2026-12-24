package portaljoin

import (
	"fmt"
	"time"
)

// Calendar quarters and semesters have no Go time layout. Their labels
// describe whole intervals. The internal date denotes the start boundary.
var intervals = map[string]struct {
	letter byte
	months int
}{
	"quarter":  {'Q', 3},
	"semester": {'S', 6},
}

func periodMonth(suffix, grain string) (int, bool) {
	span, ok := intervals[grain]
	if !ok || len(suffix) != 2 || suffix[0] != span.letter || suffix[1] < '1' || suffix[1] > '9' {
		return 0, false
	}
	m := 1 + int(suffix[1]-'1')*span.months
	return m, m <= 12
}

func formatBucket(t time.Time, grain string) string {
	if span, ok := intervals[grain]; ok {
		return fmt.Sprintf("%04d-%c%d", t.Year(), span.letter, 1+(int(t.Month())-1)/span.months)
	}
	return t.Format(layouts[grain])
}

func parseBucket(s, grain string, loc *time.Location) (time.Time, error) {
	if _, ok := intervals[grain]; !ok {
		return time.ParseInLocation(layouts[grain], s, loc)
	}
	if len(s) == 7 && s[4] == '-' {
		y, ok := timeDigits(s[:4], 4, 4)
		m, valid := periodMonth(s[5:], grain)
		if ok && y > 0 && valid {
			return time.Date(y, time.Month(m), 1, 0, 0, 0, 0, loc), nil
		}
	}
	return time.Time{}, invalid("use a calendar quarter or semester boundary")
}
