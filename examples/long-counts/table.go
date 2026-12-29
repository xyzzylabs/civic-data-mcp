package main

import (
	"encoding/csv"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type result struct {
	Schema  string `json:"schema"`
	Rows    []row  `json:"rows"`
	Ignored []int  `json:"ignored"`
}

type row struct {
	Group       string `json:"group"`
	Yes         int    `json:"yes"`
	Total       int    `json:"total"`
	YesRecord   int    `json:"yes_record"`
	TotalRecord int    `json:"total_record"`
}

var groupID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func validName(s string) bool {
	return len(s) > 0 && len(s) <= 128 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Exact lookup validates selectors and cell names against these same rules.
func indexNames(names []string) (map[string]int, bool) {
	index := make(map[string]int, len(names))
	for i, name := range names {
		if _, exists := index[name]; exists || !validName(name) {
			return nil, false
		}
		index[name] = i
	}
	return index, true
}

func count(s string) (int, bool) {
	if len(s) == 0 || len(s) > 7 {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0 && n <= 1_000_000 && strconv.Itoa(n) == s
}

// Check record boundaries before encoding/csv can skip a blank line.
// Newlines inside quoted fields are part of the same record.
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
	columns, ok := indexNames(header)
	g, hasGroup := columns[q.group]
	k, hasIndicator := columns[q.indicator]
	v, hasValue := columns[q.value]
	if !ok || !hasGroup || !hasIndicator || !hasValue || g == k || k == v || g == v {
		return result{}, false
	}

	indicators, ok := indexNames(append([]string{q.numerator, q.denominator}, q.ignore...))
	if !ok {
		return result{}, false
	}
	out := result{Schema: "long_rows/v1", Rows: make([]row, len(q.labels)), Ignored: []int{}}
	byRaw := map[string]int{}
	groups := map[string]bool{}
	for i, l := range q.labels {
		_, exists := byRaw[l.raw]
		if exists || !validName(l.raw) || groups[l.group] || !groupID.MatchString(l.group) {
			return result{}, false
		}
		byRaw[l.raw] = i
		groups[l.group] = true
		out.Rows[i].Group = l.group
	}

	for record := 1; r.InputOffset() < int64(len(q.csv)); record++ {
		if record > 5000 {
			return result{}, false
		}
		fields, ok := readRecord(r, q.csv)
		if !ok {
			return result{}, false
		}
		i, knownGroup := byRaw[fields[g]]
		indicator := fields[k]
		_, knownIndicator := indicators[indicator]
		if !knownGroup || !knownIndicator {
			return result{}, false
		}
		if indicator != q.numerator && indicator != q.denominator {
			out.Ignored = append(out.Ignored, record)
			continue
		}
		n, ok := count(fields[v])
		if !ok {
			return result{}, false
		}
		// Record zero denotes a missing cell, leaving a count of zero valid.
		row := &out.Rows[i]
		if indicator == q.numerator && row.YesRecord == 0 {
			row.Yes, row.YesRecord = n, record
		} else if indicator == q.denominator && row.TotalRecord == 0 {
			row.Total, row.TotalRecord = n, record
		} else {
			return result{}, false
		}
	}
	for _, row := range out.Rows {
		if row.YesRecord == 0 || row.TotalRecord == 0 || row.Yes > row.Total {
			return result{}, false
		}
	}
	return out, true
}
