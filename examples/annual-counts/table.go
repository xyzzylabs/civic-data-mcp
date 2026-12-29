package main

import (
	"encoding/csv"
	"strconv"
	"strings"
	"unicode"
)

type result struct {
	Schema string `json:"schema"`
	Rows   []row  `json:"rows"`
}

type row struct {
	Year   int    `json:"year"`
	Group  string `json:"group"`
	Count  *int   `json:"count"`
	Record int    `json:"record"`
}

type key struct {
	year  int
	group string
}

func parseCount(s string) (*int, bool) {
	if s == "" {
		return nil, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 1_000_000_000 || strconv.Itoa(n) != s {
		return nil, false
	}
	return &n, true
}

// encoding/csv skips blank lines. Check only at logical record boundaries
// so quoted fields can still contain commas and embedded newlines.
func readRecord(r *csv.Reader, text string) ([]string, bool) {
	rest := text[r.InputOffset():]
	if strings.HasPrefix(rest, "\n") || strings.HasPrefix(rest, "\r\n") {
		return nil, false
	}
	fields, err := r.Read()
	return fields, err == nil
}

func project(q query) (result, bool) {
	r := csv.NewReader(strings.NewReader(q.csv))
	header, ok := readRecord(r, q.csv)
	if !ok || len(header) > 64 || strings.HasSuffix(q.csv, "\r") {
		return result{}, false
	}
	columns := make(map[string]int, len(header))
	for i, name := range header {
		if _, exists := columns[name]; name == "" || exists {
			return result{}, false
		}
		columns[name] = i
	}
	y, hasYear := columns[q.year]
	g, hasGroup := columns[q.group]
	c, hasCount := columns[q.count]
	if !hasYear || !hasGroup || !hasCount || y == g || y == c || g == c {
		return result{}, false
	}

	out := result{Schema: "annual_rows/v1"}
	seen := map[key]bool{}
	for record := 1; r.InputOffset() < int64(len(q.csv)); record++ {
		if record > 5000 {
			return result{}, false
		}
		fields, ok := readRecord(r, q.csv)
		if !ok {
			return result{}, false
		}
		year, err := strconv.Atoi(fields[y])
		if err != nil || len(fields[y]) != 4 || year < 1900 || year > 2100 {
			return result{}, false
		}
		group := fields[g]
		if group == "" || len(group) > 128 || strings.TrimSpace(group) != group || strings.IndexFunc(group, unicode.IsControl) >= 0 {
			return result{}, false
		}
		pair := key{year, group}
		count, ok := parseCount(fields[c])
		if !ok || seen[pair] {
			return result{}, false
		}
		seen[pair] = true
		out.Rows = append(out.Rows, row{year, group, count, record})
	}
	return out, len(out.Rows) > 0
}
