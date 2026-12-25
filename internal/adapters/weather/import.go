package weather

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type observation struct {
	Station, Variable, Time, Base, Flag, Value string
}

// Reject duplicate object fields, especially contradictory quality flags.
// Socrata sends the selected values as strings and may omit null fields.
func (row *observation) decode(d *json.Decoder) bool {
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	remaining := map[string]*string{
		"codi_estacio": &row.Station, "codi_variable": &row.Variable,
		"data_lectura": &row.Time, "codi_base": &row.Base,
		"codi_estat": &row.Flag, "valor_lectura": &row.Value,
	}
	for d.More() {
		key, err := d.Token()
		field, ok := key.(string)
		if err != nil || !ok || remaining[field] == nil || d.Decode(remaining[field]) != nil {
			return false
		}
		delete(remaining, field)
	}
	tok, err := d.Token()
	return err == nil && tok == json.Delim('}')
}

func read(f *os.File, m *snapshot.Manifest, start, end time.Time) (any, error) {
	const maxBytes = 4 << 20
	if m.Bytes > maxBytes {
		return nil, fail("budget_exceeded", "XEMA page exceeds 4 MiB")
	}
	raw, err := io.ReadAll(io.NewSectionReader(f, 0, m.Bytes))
	if err != nil || int64(len(raw)) != m.Bytes {
		return nil, fail("storage_error", "cannot read XEMA page")
	}
	if !utf8.Valid(raw) {
		return nil, fail("unsupported_format", "expected UTF-8 JSON")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return nil, fail("unsupported_format", "expected XEMA JSON array")
	}
	idx := &Index{Stations: make(map[string][]readings), start: start}
	var first, last time.Time
	for d.More() {
		var row observation
		if !row.decode(d) {
			return nil, fail("schema_changed", "invalid XEMA row or unexpected fields")
		}
		m.Clock.Total++
		// Socrata's floating timestamp encodes Universal Time in this dataset.
		t, err := time.Parse("2006-01-02T15:04:05", row.Time)
		if err != nil || t.Truncate(30*time.Minute) != t || row.Base != "SH" {
			return nil, fail("schema_changed", "expected SH interval starts at :00 or :30 UTC")
		}
		if t.Before(start) || !t.Before(end) {
			return nil, fail("outside_coverage", "XEMA row falls outside the declared month")
		}
		if !stationAllowed(m, row.Station) || (row.Variable != "32" && row.Variable != "35") {
			return nil, fail("schema_changed", "unexpected XEMA station or variable")
		}
		if first.IsZero() || t.Before(first) {
			first = t
		}
		if t.After(last) {
			last = t
		}
		values := idx.Stations[row.Station]
		if values == nil {
			values = make([]readings, int(end.Sub(start)/time.Hour))
			idx.Stations[row.Station] = values
		}
		hour := &values[int(t.Sub(start)/time.Hour)]
		target := &hour.Temperature
		if row.Variable == "35" {
			target = &hour.Precipitation
		}
		s := &target[t.Minute()/30]
		if s.State != absent {
			return nil, fail("ambiguous_edition", "duplicate XEMA station, variable and interval")
		}
		*s = row.classify()
		switch s.State {
		case valid:
			m.Counts.Rows++
		case missingFlag:
			m.Excluded.MissingFlag++
		case rejectedFlag:
			m.Excluded.RejectedFlag++
		case missingValue:
			m.Counts.MissingValue++
		default:
			m.Counts.InvalidValue++
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim(']') || d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, fail("schema_changed", "incomplete or trailing XEMA JSON")
	}
	if first.IsZero() {
		return nil, fail("outside_coverage", "no XEMA observations")
	}
	m.ObservedFirstUTC = first.Format(time.RFC3339)
	m.ObservedLastUTC = last.Format(time.RFC3339)
	return idx, nil
}

func (row observation) classify() slot {
	switch {
	case strings.TrimSpace(row.Flag) == "":
		return slot{State: missingFlag}
	case row.Flag != "V":
		return slot{State: rejectedFlag}
	case row.Value == "":
		return slot{State: missingValue}
	}
	// Both variables have one decimal place in the XEMA codebook. Keep
	// integer tenths until the final sum or mean, with zero preserved.
	whole, fraction, dotted := strings.Cut(row.Value, ".")
	if len(row.Value) > 32 || whole == "" || whole == "-" || whole == "+" || (dotted && fraction == "") {
		return slot{State: invalidValue}
	}
	fraction = strings.TrimRight(fraction, "0")
	if len(fraction) > 1 {
		return slot{State: invalidValue}
	}
	if fraction == "" {
		fraction = "0"
	}
	n, err := strconv.ParseInt(whole+fraction, 10, 32)
	if err != nil || (row.Variable == "35" && n < 0) {
		return slot{State: invalidValue}
	}
	return slot{State: valid, Tenths: int32(n)}
}
