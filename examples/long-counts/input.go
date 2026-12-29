package main

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// encoding/json otherwise replaces invalid UTF-8 and unpaired surrogates.
func validJSON(raw []byte) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}
	// The JSON syntax check above guarantees complete escape sequences.
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		code, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		i += 4
		if !utf16.IsSurrogate(rune(code)) {
			continue
		}
		if !bytes.HasPrefix(raw[i+1:], []byte(`\u`)) {
			return false
		}
		next, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if utf16.DecodeRune(rune(code), rune(next)) == utf8.RuneError {
			return false
		}
		i += 6
	}
	return true
}

type reader struct{ *json.Decoder }
type field func() bool

func (d reader) take(delim json.Delim) bool {
	t, err := d.Token()
	return err == nil && t == delim
}

func (d reader) text(dst *string) field {
	return func() bool {
		t, err := d.Token()
		s, ok := t.(string)
		*dst = s
		return err == nil && ok
	}
}

// Remove each decoded key on use. All keys are required and case-sensitive.
func (d reader) object(fields map[string]field) bool {
	if !d.take('{') {
		return false
	}
	for d.More() {
		t, err := d.Token()
		k, ok := t.(string)
		if err != nil || !ok || fields[k] == nil || !fields[k]() {
			return false
		}
		delete(fields, k)
	}
	return d.take('}') && len(fields) == 0
}

func (d reader) array(limit int, item field) field {
	return func() bool {
		if !d.take('[') {
			return false
		}
		for d.More() {
			if limit == 0 || !item() {
				return false
			}
			limit--
		}
		return d.take(']')
	}
}

type label struct{ raw, group string }

type query struct {
	csv, group, indicator, value string
	numerator, denominator       string
	ignore                       []string
	labels                       []label
}

func parse(raw []byte) (query, bool) {
	if !validJSON(raw) {
		return query{}, false
	}
	d := reader{json.NewDecoder(bytes.NewReader(raw))}
	var q query
	var schema string
	ok := d.object(map[string]field{
		"schema":      d.text(&schema),
		"csv":         d.text(&q.csv),
		"group":       d.text(&q.group),
		"indicator":   d.text(&q.indicator),
		"value":       d.text(&q.value),
		"numerator":   d.text(&q.numerator),
		"denominator": d.text(&q.denominator),
		"ignore": d.array(32, func() bool {
			var name string
			if !d.text(&name)() {
				return false
			}
			q.ignore = append(q.ignore, name)
			return true
		}),
		"labels": d.array(128, func() bool {
			var l label
			if !d.object(map[string]field{"raw": d.text(&l.raw), "group": d.text(&l.group)}) {
				return false
			}
			q.labels = append(q.labels, l)
			return true
		}),
	})
	return q, ok && schema == "long_counts/v1" && len(q.csv) <= 256<<10 && len(q.labels) > 0
}
