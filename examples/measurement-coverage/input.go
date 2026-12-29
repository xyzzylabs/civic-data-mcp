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

func (d reader) id(dst *string) func() bool {
	return func() bool {
		token, err := d.Token()
		s, ok := token.(string)
		if err != nil || !ok || !validID.MatchString(s) {
			return false
		}
		*dst = s
		return true
	}
}

func (d reader) endpoint(dst *int64) func() bool {
	return func() bool {
		token, err := d.Token()
		number, ok := token.(json.Number)
		if err != nil || !ok {
			return false
		}
		value, err := number.Int64()
		if err != nil || value < 0 || value > 1_000_000_000 {
			return false
		}
		*dst = value
		return true
	}
}

func (d reader) fields(v *dimensions) map[string]func() bool {
	return map[string]func() bool{
		"scope": d.id(&v.scope), "grain": d.id(&v.grain), "unit": d.id(&v.unit),
		"start": d.endpoint(&v.start), "end": d.endpoint(&v.end),
	}
}

func (d reader) readRecord(r *record) bool {
	fields := d.fields(&r.dimensions)
	fields["id"] = d.id(&r.id)
	fields["measure"] = d.id(&r.measure)
	fields["access"] = d.id(&r.access)
	return d.object(fields) && r.start <= r.end &&
		(r.access == "fragment" || r.access == "metadata" || r.access == "denied")
}

func parse(raw []byte) (query, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return query{}, invalid
	}
	d := reader{json.NewDecoder(bytes.NewReader(raw))}
	d.UseNumber()
	var q query
	fields := d.fields(&q.dimensions)
	fields["schema"] = func() bool { return d.take("coverage_query/v1") }
	fields["needs"] = func() bool {
		seen := map[string]bool{}
		return d.array(64, func() bool {
			var need string
			if !d.id(&need)() || seen[need] {
				return false
			}
			seen[need] = true
			q.needs = append(q.needs, need)
			return true
		})
	}
	fields["records"] = func() bool {
		seen := map[string]bool{}
		return d.array(128, func() bool {
			var r record
			if !d.readRecord(&r) || seen[r.id] {
				return false
			}
			seen[r.id] = true
			q.records = append(q.records, r)
			return true
		})
	}
	if !d.object(fields) || len(q.needs) == 0 || q.start > q.end {
		return query{}, invalid
	}
	return q, nil
}
