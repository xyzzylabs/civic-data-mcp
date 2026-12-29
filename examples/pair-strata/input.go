package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"unicode/utf8"
)

var validID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")

type reader struct{ *json.Decoder }

func (d reader) take(want any) bool {
	v, err := d.Token()
	return err == nil && v == want
}

// Consume each required field once, with exact spelling after JSON decoding.
func (d reader) object(fields map[string]func() bool) bool {
	if !d.take(json.Delim('{')) {
		return false
	}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] == nil || !fields[key]() {
			return false
		}
		delete(fields, key)
	}
	return d.take(json.Delim('}')) && len(fields) == 0
}

func (d reader) array(limit int, item func() bool) bool {
	if !d.take(json.Delim('[')) {
		return false
	}
	for d.More() {
		if limit == 0 || !item() {
			return false
		}
		limit--
	}
	return d.take(json.Delim(']'))
}

func (d reader) id() string {
	token, err := d.Token()
	s, ok := token.(string)
	if err != nil || !ok || !validID.MatchString(s) {
		return ""
	}
	return s
}

func (d reader) numbers(dst *[]int, minValue int64) bool {
	return d.array(maxColumns, func() bool {
		token, err := d.Token()
		number, ok := token.(json.Number)
		if err != nil || !ok {
			return false
		}
		value, err := number.Int64()
		if err != nil || value < minValue || value > maxNumber {
			return false
		}
		*dst = append(*dst, int(value))
		return true
	})
}

func (d reader) readRow(r *row) bool {
	return d.object(map[string]func() bool{
		"id": func() bool {
			r.id = d.id()
			return r.id != ""
		},
		"keys": func() bool {
			return d.array(maxColumns, func() bool {
				key := d.id()
				if key == "" {
					return false
				}
				r.keys = append(r.keys, key)
				return true
			}) && len(r.keys) > 0
		},
		"values": func() bool { return d.numbers(&r.values, 0) },
	})
}

func parse(raw []byte) (request, error) {
	var q request
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return q, invalid
	}
	d := reader{json.NewDecoder(bytes.NewReader(raw))}
	d.UseNumber()
	seen := map[string]bool{}
	ok := d.object(map[string]func() bool{
		"schema": func() bool { return d.take("strata_request/v1") },
		"rows": func() bool {
			return d.array(maxRows, func() bool {
				var r row
				if !d.readRow(&r) || seen[r.id] {
					return false
				}
				seen[r.id] = true
				q.rows = append(q.rows, r)
				return true
			})
		},
		"widths": func() bool { return d.numbers(&q.widths, 1) },
	})
	if !ok || len(q.rows) < 2 {
		return request{}, invalid
	}
	for _, r := range q.rows {
		if len(r.keys) != len(q.rows[0].keys) || len(r.values) != len(q.widths) {
			return request{}, invalid
		}
	}
	return q, nil
}
