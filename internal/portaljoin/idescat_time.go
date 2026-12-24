package portaljoin

import (
	"slices"
	"strings"
	"time"
)

// Only use calendar category codes of the observed JSON-stat time
// dimensions. A survey's day-of-week or time-of-day breakdown, a label,
// the release date and a year embedded in a title are not periods.
func idescatTimeAxis(t table, loc *time.Location) Axis {
	var cs []Candidate
	for _, field := range t.fields {
		// Automatically resolved cubes carry the publisher's role.time.
		// Older explicit leaf captures predate that metadata.
		if selected := t.scope.IdescatSelection; selected != nil && !slices.Contains(selected.Time, field.Name) {
			continue
		}
		switch field.Name {
		case "YEAR", "SEMESTER", "QUARTER", "MONTH":
			cs = append(cs, Candidate{Fields: []string{field.Name}, Kind: strings.ToLower(field.Name)})
		}
	}
	return infer(t.rows, cs, func(r Row, c Candidate) (Stamp, string) {
		return t.scope.stamp(r, c, loc)
	}, nil)
}

func (s Scope) stamp(row Row, c Candidate, loc *time.Location) (Stamp, string) {
	if s.Portal != "idescat" {
		return parseTime(row, c, loc)
	}
	v := row[c.Fields[0]]
	code, isText := v.(string)
	if v == nil || isText && code == "" {
		return Stamp{}, "missing"
	}
	if len(code) < 4 {
		return Stamp{}, "invalid"
	}
	y, ok := timeDigits(code[:4], 4, 4)
	if !ok || y == 0 {
		return Stamp{}, "invalid"
	}
	m := 1
	switch c.Kind {
	case "year":
		ok = len(code) == 4
	case "month":
		if len(code) != 7 || code[4] != 'M' {
			return Stamp{}, "invalid"
		}
		m, ok = timeDigits(code[5:], 2, 2)
		ok = ok && m >= 1 && m <= 12
	case "semester", "quarter":
		m, ok = periodMonth(code[4:], c.Kind)
	default:
		ok = false
	}
	if !ok {
		return Stamp{}, "invalid"
	}
	return Stamp{At: time.Date(y, time.Month(m), 1, 0, 0, 0, 0, loc), Grain: c.Kind}, ""
}

// A projected key-only page has no measure. For pages carrying the
// measure, a JSON null is a missing observation even with valid keys.
func (s Scope) missingCell(row Row) bool {
	if s.Portal != "idescat" {
		return false
	}
	v, projected := row["value"]
	return projected && v == nil
}
