// Command count-table projects validated CSV counts into ordered JSON rows.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"unicode/utf8"
)

const maxInput = 1 << 20

type query struct {
	csv, group, numerator, denominator string
	filterColumn, filterValue          string
}

type result struct {
	Schema string `json:"schema"`
	Rows   []row  `json:"rows"`
}

type decoder struct{ *json.Decoder }

func (d decoder) take(want any) bool {
	t, err := d.Token()
	return err == nil && t == want
}

func (d decoder) text(dst *string) func() bool {
	return func() bool {
		t, err := d.Token()
		s, ok := t.(string)
		*dst = s
		return err == nil && ok
	}
}

// Consume each required key exactly once, with case-sensitive spelling.
func (d decoder) object(fields map[string]func() bool) bool {
	if !d.take(json.Delim('{')) {
		return false
	}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || fields[key] == nil || !fields[key]() {
			return false
		}
		delete(fields, key)
	}
	return d.take(json.Delim('}')) && len(fields) == 0
}

func readQuery(in io.Reader) (query, bool) {
	raw, err := io.ReadAll(io.LimitReader(in, maxInput+1))
	if err != nil || len(raw) > maxInput || !utf8.Valid(raw) || !json.Valid(raw) {
		return query{}, false
	}
	var q query
	d := decoder{json.NewDecoder(bytes.NewReader(raw))}
	ok := d.object(map[string]func() bool{
		"schema":      func() bool { return d.take("count_table/v1") },
		"csv":         d.text(&q.csv),
		"group":       d.text(&q.group),
		"numerator":   d.text(&q.numerator),
		"denominator": d.text(&q.denominator),
		"filter": func() bool {
			return d.object(map[string]func() bool{
				"column": d.text(&q.filterColumn),
				"value":  d.text(&q.filterValue),
			})
		},
	})
	return q, ok
}

func run(args []string, in io.Reader, out, stderr io.Writer) int {
	if len(args) == 0 {
		if q, ok := readQuery(in); ok {
			rows, valid := project(q)
			if valid && json.NewEncoder(out).Encode(result{"count_rows/v1", rows}) == nil {
				return 0
			}
		}
	}
	fmt.Fprintln(stderr, "invalid count table")
	return 1
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
