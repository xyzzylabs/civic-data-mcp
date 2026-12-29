package main

import (
	"cmp"
	"encoding/csv"
	"slices"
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
	Year    int    `json:"year"`
	Group   string `json:"group"`
	Values  []*int `json:"values"`
	Records []int  `json:"records"`
}

type pair struct {
	year  int
	group string
}

type cell struct {
	pair
	metric string
}

func validName(s string) bool {
	return s != "" && len(s) <= 128 && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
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

type columns struct{ year, group, metric, value int }

func selectColumns(header []string, q query) (columns, bool) {
	if len(header) > 64 {
		return columns{}, false
	}
	index := make(map[string]int, len(header))
	for i, name := range header {
		if _, exists := index[name]; name == "" || exists {
			return columns{}, false
		}
		index[name] = i
	}
	// A header can serve only one role.
	take := func(name string) int {
		i, found := index[name]
		if !found {
			return -1
		}
		delete(index, name)
		return i
	}
	c := columns{take(q.year), take(q.group), take(q.metric), take(q.value)}
	return c, c.year >= 0 && c.group >= 0 && c.metric >= 0 && c.value >= 0
}

func project(q query) (result, bool) {
	selected := make(map[string]int, len(q.selected))
	for i, name := range q.selected {
		if _, exists := selected[name]; exists || !validName(name) {
			return result{}, false
		}
		selected[name] = i
	}

	r := csv.NewReader(strings.NewReader(q.csv))
	header, ok := readRecord(r, q.csv)
	if !ok || strings.HasSuffix(q.csv, "\r") {
		return result{}, false
	}
	c, ok := selectColumns(header, q)
	if !ok {
		return result{}, false
	}

	out := result{Schema: "annual_panel_result/v1", Ignored: []int{}}
	index := map[pair]int{}
	seen := map[cell]bool{}
	for record := 1; r.InputOffset() < int64(len(q.csv)); record++ {
		if record > 5000 {
			return result{}, false
		}
		fields, ok := readRecord(r, q.csv)
		if !ok {
			return result{}, false
		}
		year, err := strconv.Atoi(fields[c.year])
		if err != nil || len(fields[c.year]) != 4 || year < 1900 || year > 2100 {
			return result{}, false
		}
		group, metric := fields[c.group], fields[c.metric]
		key := pair{year, group}
		id := cell{key, metric}
		if !validName(group) || !validName(metric) || seen[id] {
			return result{}, false
		}
		seen[id] = true

		// Retain the observed pair even when every metric is unselected.
		i, exists := index[key]
		if !exists {
			i = len(out.Rows)
			index[key] = i
			out.Rows = append(out.Rows, row{
				Year: year, Group: group,
				Values: make([]*int, len(selected)), Records: make([]int, len(selected)),
			})
		}
		j, wanted := selected[metric]
		if !wanted {
			out.Ignored = append(out.Ignored, record)
			continue
		}
		value, ok := parseCount(fields[c.value])
		if !ok {
			return result{}, false
		}
		out.Rows[i].Values[j] = value
		// A positive ordinal distinguishes an empty cell from an absent metric.
		out.Rows[i].Records[j] = record
	}
	slices.SortFunc(out.Rows, func(a, b row) int {
		if a.Year != b.Year {
			return cmp.Compare(a.Year, b.Year)
		}
		return cmp.Compare(a.Group, b.Group)
	})
	return out, len(out.Rows) > 0
}
