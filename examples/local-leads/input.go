package main

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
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

func parse(raw []byte) (query, error) {
	if !validJSON(raw) {
		return query{}, invalid
	}
	d := reader{json.NewDecoder(bytes.NewReader(raw))}
	var q query
	var schema string
	terms, ids := map[string]bool{}, map[string]bool{}
	ok := d.object(map[string]field{
		"schema": d.text(&schema),
		"terms": d.array(16, func() bool {
			var term string
			if !d.text(&term)() || len(term) > 128 || strings.TrimSpace(term) == "" {
				return false
			}
			if terms[term] {
				return false
			}
			terms[term] = true
			q.terms = append(q.terms, strings.ToLower(term))
			return true
		}),
		"records": d.array(128, func() bool {
			var r record
			if !d.object(map[string]field{
				"id": d.text(&r.id), "title": d.text(&r.title), "text": d.text(&r.text),
				"family": d.text(&r.family), "measure": d.text(&r.measure),
				"locator": d.text(&r.locator), "access": d.text(&r.access),
			}) || !r.valid() || ids[r.id] {
				return false
			}
			ids[r.id] = true
			q.records = append(q.records, r)
			return true
		}),
	})
	if !ok || schema != "lead_query/v1" || len(q.terms) == 0 {
		return query{}, invalid
	}
	return q, nil
}
