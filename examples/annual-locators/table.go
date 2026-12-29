package main

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode"
)

type result struct {
	Schema string `json:"schema"`
	Digest string `json:"digest"`
	Rows   []row  `json:"rows"`
}

type row struct {
	Record int    `json:"record"`
	Year   int    `json:"year"`
	Group  string `json:"group"`
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Digest string `json:"digest"`
}

type key struct {
	year  int
	group string
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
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
	if !hasYear || !hasGroup || y == g {
		return result{}, false
	}

	out := result{Schema: "annual_locations_result/v1", Digest: digest(q.csv)}
	seen := map[key]bool{}
	for record := 1; r.InputOffset() < int64(len(q.csv)); record++ {
		if record > 5000 {
			return result{}, false
		}
		start := r.InputOffset()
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
		if seen[pair] {
			return result{}, false
		}
		seen[pair] = true

		// Read decodes quotes and normalizes embedded CRLF. Slice the original
		// bytes instead, excluding just the outer record terminator.
		raw := q.csv[start:r.InputOffset()]
		if body, terminated := strings.CutSuffix(raw, "\n"); terminated {
			raw = strings.TrimSuffix(body, "\r")
		}
		out.Rows = append(out.Rows, row{
			Record: record, Year: year, Group: group,
			Start: start, End: start + int64(len(raw)), Digest: digest(raw),
		})
	}
	return out, len(out.Rows) > 0
}
