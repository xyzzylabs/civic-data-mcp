package main

import (
	"encoding/csv"
	"regexp"
	"strconv"
	"strings"
)

var label = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type row struct {
	Group string `json:"group"`
	Yes   int    `json:"yes"`
	Total int    `json:"total"`
}

func count(s string) (int, bool) {
	if len(s) == 0 || len(s) > 7 {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0 && n <= 1_000_000 && strconv.Itoa(n) == s
}

type columns struct {
	group, yes, total, filter int
}

// Removing a selected column prevents two roles from sharing a field.
func selectColumns(header []string, q query) (columns, bool) {
	if len(header) > 64 {
		return columns{}, false
	}
	index := make(map[string]int, len(header))
	for i, name := range header {
		if _, exists := index[name]; exists || !label.MatchString(name) {
			return columns{}, false
		}
		index[name] = i
	}
	take := func(name string) int {
		i, found := index[name]
		if !found {
			return -1
		}
		delete(index, name)
		return i
	}
	c := columns{take(q.group), take(q.numerator), take(q.denominator), -1}
	if q.filterColumn != "" || q.filterValue != "" {
		c.filter = take(q.filterColumn)
		if c.filter < 0 || !label.MatchString(q.filterValue) {
			return columns{}, false
		}
	}
	return c, c.group >= 0 && c.yes >= 0 && c.total >= 0
}

func project(q query) ([]row, bool) {
	r := csv.NewReader(strings.NewReader(q.csv))
	// encoding/csv silently skips blank lines. Check only record boundaries
	// so that embedded newlines inside a quoted field remain valid.
	read := func() ([]string, bool) {
		rest := q.csv[r.InputOffset():]
		if strings.HasPrefix(rest, "\n") || strings.HasPrefix(rest, "\r\n") {
			return nil, false
		}
		fields, err := r.Read()
		return fields, err == nil
	}
	header, ok := read()
	if !ok || strings.HasSuffix(q.csv, "\r") {
		return nil, false
	}
	c, ok := selectColumns(header, q)
	if !ok {
		return nil, false
	}
	rows := []row{}
	records := 0
	for r.InputOffset() < int64(len(q.csv)) {
		records++
		if records > 5000 {
			return nil, false
		}
		fields, ok := read()
		if !ok {
			return nil, false
		}
		x, xOK := count(fields[c.yes])
		n, nOK := count(fields[c.total])
		if !label.MatchString(fields[c.group]) || !xOK || !nOK || x > n {
			return nil, false
		}
		if c.filter < 0 || fields[c.filter] == q.filterValue {
			rows = append(rows, row{fields[c.group], x, n})
		}
	}
	return rows, records > 0
}
