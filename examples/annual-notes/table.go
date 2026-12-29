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
	Record int     `json:"record"`
	Year   int     `json:"year"`
	Group  string  `json:"group"`
	Note   *string `json:"note"`
}

type key struct {
	year  int
	group string
}

func parseNote(s string) (*string, bool) {
	if s == "" {
		return nil, true
	}
	// Trim only for validation. Preserve the exact nonempty CSV value.
	if len(s) > 1024 || strings.TrimSpace(s) == "" {
		return nil, false
	}
	// encoding/csv normalizes CRLF to LF before validation.
	for _, r := range s {
		if r != '\n' && unicode.IsControl(r) {
			return nil, false
		}
	}
	return &s, true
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
	n, hasNote := columns[q.note]
	if !hasYear || !hasGroup || !hasNote || y == g || y == n || g == n {
		return result{}, false
	}

	out := result{Schema: "note_rows/v1"}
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
		note, ok := parseNote(fields[n])
		if !ok || seen[pair] {
			return result{}, false
		}
		seen[pair] = true
		out.Rows = append(out.Rows, row{Record: record, Year: year, Group: group, Note: note})
	}
	return out, len(out.Rows) > 0
}
