package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"unicode/utf8"
)

var (
	validID    = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")
	validAlias = regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$")
	validField = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,127}$")
)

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

// Concept and layer entries share the same structure but have different limits.
func (d reader) entries(dst *[]entry, key string, count, size int, pattern *regexp.Regexp) func() bool {
	ids := map[string]bool{}
	return func() bool {
		return d.array(count, func() bool {
			var e entry
			names := map[string]bool{}
			ok := d.object(map[string]func() bool{
				"id": func() bool {
					t, err := d.Token()
					id, ok := t.(string)
					e.id = id
					return err == nil && ok && validID.MatchString(id) && !ids[id]
				},
				key: func() bool {
					return d.array(size, func() bool {
						t, err := d.Token()
						name, ok := t.(string)
						if err != nil || !ok || !pattern.MatchString(name) || names[name] {
							return false
						}
						names[name] = true
						e.names = append(e.names, name)
						return true
					})
				},
			})
			if !ok {
				return false
			}
			ids[e.id] = true
			*dst = append(*dst, e)
			return true
		})
	}
}

func parse(raw []byte) (query, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return query{}, invalid
	}
	d := reader{json.NewDecoder(bytes.NewReader(raw))}
	var q query
	ok := d.object(map[string]func() bool{
		"schema":   func() bool { return d.take("field_query/v1") },
		"concepts": d.entries(&q.concepts, "aliases", 32, 32, validAlias),
		"layers":   d.entries(&q.layers, "fields", 64, 128, validField),
	})
	if !ok || len(q.concepts) == 0 {
		return query{}, invalid
	}
	return q, nil
}
