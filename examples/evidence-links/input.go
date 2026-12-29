package main

import (
	"bytes"
	"encoding/json"
	"slices"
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

// Compare decoded strings before lowercasing search terms.
func (d reader) distinct(dst *[]string) field {
	return d.array(16, func() bool {
		var value string
		if !d.text(&value)() || slices.Contains(*dst, value) {
			return false
		}
		*dst = append(*dst, value)
		return true
	})
}

func parse(raw []byte) (query, error) {
	if !validJSON(raw) {
		return query{}, invalid
	}
	d := reader{json.NewDecoder(bytes.NewReader(raw))}
	var q query
	var schema string
	ids := map[string]bool{}
	ok := d.object(map[string]field{
		"schema": d.text(&schema),
		"terms":  d.distinct(&q.terms),
		"records": d.array(128, func() bool {
			var r record
			if !d.object(map[string]field{
				"id": d.text(&r.id), "family": d.text(&r.family),
				"title": d.text(&r.title), "text": d.text(&r.text),
				"locator": d.text(&r.locator), "access": d.text(&r.access),
				"requires": d.distinct(&r.requires),
			}) || !r.valid() || ids[r.id] {
				return false
			}
			ids[r.id] = true
			q.records = append(q.records, r)
			return true
		}),
	})
	if !ok || schema != "link_query/v1" || len(q.terms) == 0 {
		return query{}, invalid
	}
	for i, term := range q.terms {
		if len(term) > 128 || strings.TrimSpace(term) == "" {
			return query{}, invalid
		}
		q.terms[i] = strings.ToLower(term)
	}
	return q, nil
}
