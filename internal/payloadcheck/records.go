package payloadcheck

import (
	"bytes"
	"encoding/csv"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validFields(fields []string) bool {
	if len(fields) > MaxFields {
		return false
	}
	for i, field := range fields {
		if len(field) > 256 || !utf8.ValidString(field) || strings.TrimSpace(field) == "" ||
			strings.IndexFunc(field, unicode.IsControl) >= 0 || slices.Contains(fields[:i], field) {
			return false
		}
	}
	return true
}

// Bound the number of fields before encoding/csv allocates column positions.
// Quoted line breaks are data. Doubled quotes toggle twice, leaving the quote
// state unchanged. encoding/csv remains responsible for strict CSV syntax.
func delimiter(data []byte) (rune, string) {
	var sep byte
	var quoted bool
	start, fields := 0, 1
	for i, b := range data {
		if b == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		switch b {
		case '\n':
			if i == start || i == start+1 && data[start] == '\r' {
				return 0, "blank_record"
			}
			if sep == 0 {
				return 0, "missing_delimiter"
			}
			start, fields = i+1, 1
		case ',', ';', '\t':
			if sep == 0 {
				sep = b
			}
			if sep != b && start == 0 {
				return 0, "ambiguous_delimiter"
			}
			if sep == b {
				fields++
				if fields > MaxFields {
					return 0, "column_limit"
				}
			}
		}
	}
	if sep == 0 {
		return 0, "missing_delimiter"
	}
	return rune(sep), ""
}

// CSV accepts UTF-8, an optional leading BOM and a single unambiguous
// comma, semicolon or tab dialect. Headers must be distinct and nonblank.
func checkCSV(data []byte, required []string) Report {
	if !utf8.Valid(data) {
		return reject("invalid_utf8")
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	sep, reason := delimiter(data)
	if reason != "" {
		return reject(reason)
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sep
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil || len(header) < 2 || !validFields(header) {
		return reject("invalid_header")
	}
	for _, name := range required {
		if !slices.Contains(header, name) {
			return reject("missing_columns")
		}
	}
	rows := 0
	for {
		_, err = r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return reject("invalid_csv_record")
		}
		rows++
		if rows > MaxRows {
			return reject("row_limit")
		}
	}
	if rows == 0 {
		return reject("no_data_rows")
	}
	return Report{Valid: true, Level: "records", Rows: rows, Reasons: []string{}}
}

// Only the first 21 positions have a defined schema. All other bytes in a
// station record are opaque printable ASCII. No values are inferred.
func checkStation(data []byte) Report {
	rows := 0
	for len(data) > 0 {
		line, rest, lf := bytes.Cut(data, []byte("\n"))
		data = rest
		if lf {
			line = bytes.TrimSuffix(line, []byte("\r"))
		}
		if !stationHeader.Match(line) {
			return reject("invalid_station_record")
		}
		for _, b := range line {
			if b < ' ' || b > '~' {
				return reject("invalid_station_record")
			}
		}
		rows++
		if rows > MaxRows {
			return reject("row_limit")
		}
	}
	return Report{Valid: true, Level: "records", Rows: rows, Reasons: []string{}}
}
