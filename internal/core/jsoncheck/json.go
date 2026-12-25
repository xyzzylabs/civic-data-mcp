// Package jsoncheck validates JSON envelopes before schema decoding.
package jsoncheck

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

// Catalogue envelopes contain nested, publisher-specific maps. Check all
// keys before decoding the public projection to avoid last-value wins.
func uniqueKeys(d *json.Decoder, depth int, recordsPath []string, mapKeys bool) bool {
	if depth > 40 {
		return false
	}
	tok, err := d.Token()
	if err != nil {
		return false
	}
	switch tok {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			s, ok := key.(string)
			var child []string
			if len(recordsPath) > 0 && s == recordsPath[0] {
				child = recordsPath[1:]
			}
			// encoding/json folds struct field names but preserves map keys.
			if !mapKeys {
				s = strings.ToUpper(s)
			}
			if err != nil || !ok || seen[s] || !uniqueKeys(d, depth+1, child, false) {
				return false
			}
			seen[s] = true
		}
	case json.Delim('['):
		row := recordsPath != nil && len(recordsPath) == 0
		for d.More() {
			if !uniqueKeys(d, depth+1, nil, row) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}

// UniqueJSON rejects repeated property names and trailing documents.
func UniqueJSON(b []byte) bool {
	return UniqueRecordJSON(b)
}

// UniqueRecordJSON checks duplicate keys like UniqueJSON. At the exact
// object path to a record array, its immediate row maps can have distinct
// keys differing only in case. Nested objects retain the stricter check.
func UniqueRecordJSON(b []byte, recordsPath ...string) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	return utf8.Valid(b) && uniqueKeys(d, 0, recordsPath, false) && d.Decode(new(json.RawMessage)) == io.EOF
}
