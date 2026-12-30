// Package strictinput reads bounded JSON requests and CSV records for the
// offline table tools. Callers apply their own byte and record limits.
package strictinput

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// Reader consumes exactly one validated JSON document, field by field.
type Reader struct{ d *json.Decoder }

// Fields maps required, case-sensitive object names to their decoders.
type Fields map[string]func() bool

// NewJSON rejects extra documents, invalid UTF-8 and unpaired surrogates.
// encoding/json alone silently substitutes the replacement character.
func NewJSON(raw []byte) (*Reader, bool) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, false
	}
	// json.Valid has already checked the syntax and lengths of all escapes.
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
			return nil, false
		}
		next, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if utf16.DecodeRune(rune(code), rune(next)) == utf8.RuneError {
			return nil, false
		}
		i += 6
	}
	return &Reader{json.NewDecoder(bytes.NewReader(raw))}, true
}

func (r *Reader) take(delim json.Delim) bool {
	t, err := r.d.Token()
	return err == nil && t == delim
}

// Object consumes the field map. Give each nested object its own map.
// Deleting by decoded key rejects duplicates even across escaped spellings.
func (r *Reader) Object(fields Fields) bool {
	if !r.take('{') {
		return false
	}
	for r.d.More() {
		token, err := r.d.Token()
		name, ok := token.(string)
		if err != nil || !ok || fields[name] == nil || !fields[name]() {
			return false
		}
		delete(fields, name)
	}
	return r.take('}') && len(fields) == 0
}

// Array builds a decoder for at most limit items.
func (r *Reader) Array(limit int, item func() bool) func() bool {
	return func() bool {
		if !r.take('[') {
			return false
		}
		for n := 0; r.d.More(); n++ {
			if n >= limit || !item() {
				return false
			}
		}
		return r.take(']')
	}
}

// Text builds a decoder for a required string, including the empty string.
func (r *Reader) Text(dst *string) func() bool {
	return func() bool {
		t, err := r.d.Token()
		s, ok := t.(string)
		if err != nil || !ok {
			return false
		}
		*dst = s
		return true
	}
}
