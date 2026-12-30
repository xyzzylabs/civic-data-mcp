package annualtable

import (
	"errors"
	"strings"
	"unicode"
)

// Wide projections require one record per year and group. Long tables use
// Project instead, where metric is also part of the uniqueness constraint.
func scanWide(text string, columns []string, visit func(record) error) error {
	seen := map[pair]bool{}
	return scan(text, dialect{separator: ','}, columns, func(r record) error {
		if seen[r.pair] {
			return errors.New("duplicate year and group")
		}
		seen[r.pair] = true
		return visit(r)
	})
}

type Count struct {
	Year   int    `json:"year"`
	Group  string `json:"group"`
	Count  *int   `json:"count"`
	Record int    `json:"record"`
}

// Counts reads one nullable count per observed year and group in source order.
func Counts(text, year, group, count string) ([]Count, error) {
	var rows []Count
	err := scanWide(text, []string{year, group, count}, func(r record) error {
		n, err := parseCount(r.extra[0])
		if err != nil {
			return err
		}
		rows = append(rows, Count{r.year, r.group, n, r.ordinal})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

type Note struct {
	Record int     `json:"record"`
	Year   int     `json:"year"`
	Group  string  `json:"group"`
	Note   *string `json:"note"`
}

// Notes preserves the decoded value. Quoted CRLF becomes LF, as in encoding/csv.
func Notes(text, year, group, note string) ([]Note, error) {
	var rows []Note
	err := scanWide(text, []string{year, group, note}, func(r record) error {
		item := Note{Record: r.ordinal, Year: r.year, Group: r.group}
		if s := r.extra[0]; s != "" {
			if len(s) > 1024 || strings.TrimSpace(s) == "" || strings.IndexFunc(s, func(c rune) bool { return c != '\n' && unicode.IsControl(c) }) >= 0 {
				return errors.New("invalid annual note")
			}
			item.Note = &s
		}
		rows = append(rows, item)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

type Location struct {
	Record int    `json:"record"`
	Year   int    `json:"year"`
	Group  string `json:"group"`
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Digest string `json:"digest"`
}

// Locations returns the source digest and ordered raw record locations.
func Locations(text, year, group string) (string, []Location, error) {
	var rows []Location
	err := scanWide(text, []string{year, group}, func(r record) error {
		loc := r.locate("")
		rows = append(rows, Location{r.ordinal, r.year, r.group, loc.Start, loc.End, loc.SHA256})
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return digest(text), rows, nil
}
