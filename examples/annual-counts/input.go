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

type query struct{ csv, year, group, count string }

func parse(raw []byte) (query, bool) {
	if !validJSON(raw) {
		return query{}, false
	}
	var q query
	var schema string
	// Delete each required key as it is read, including escaped spellings.
	fields := map[string]*string{
		"schema": &schema, "csv": &q.csv, "year": &q.year,
		"group": &q.group, "count": &q.count,
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return query{}, false
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		dst := fields[name]
		if err != nil || !ok || dst == nil {
			return query{}, false
		}
		value, err := d.Token()
		text, ok := value.(string)
		if err != nil || !ok {
			return query{}, false
		}
		*dst = text
		delete(fields, name)
	}
	end, err := d.Token()
	return q, err == nil && end == json.Delim('}') && len(fields) == 0 &&
		schema == "annual_table/v1" && len(q.csv) <= 256<<10
}
