package tabular

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/weather"
)

// Source cells are deliberately strings. Many numerical-looking fields
// are codes. Empty cells include absent and null properties in JSON.
var jsonFields = map[string]string{
	"air-summary": "codi_eoi,nom_estacio,municipi,contaminant,magnitud,unitats,rows_count",
	"stations":    "codi_estacio,nom_estacio,latitud,longitud,nom_municipi",
	"variables":   "codi_variable,nom_variable,unitat,acronim,codi_tipus_var,decimals",
	"culture":     "codi,data_inici,data_fi,latitud,longitud,horari",
	"local":       "any_calendari,data,ajuntament_o_nucli_municipal,codi_municipal,codi_municipi_ine,pedania,festiu,codiidescat",
	"region":      "any_calendari,data,localitzaci",
	"xema":        "codi_estacio,codi_variable,data_lectura,codi_base,codi_estat,valor_lectura",
}

func decodeText(raw []byte, agenda bool) ([]byte, error) {
	if agenda {
		if !bytes.HasPrefix(raw, []byte{0xff, 0xfe}) || len(raw)%2 != 0 {
			return nil, fail("unsupported_format", "expected UTF-16LE with BOM")
		}
		var buf bytes.Buffer
		for i := 2; i < len(raw); i += 2 {
			r := rune(binary.LittleEndian.Uint16(raw[i:]))
			if utf16.IsSurrogate(r) {
				i += 2
				if i >= len(raw) {
					return nil, fail("unsupported_format", "truncated UTF-16 pair")
				}
				r = utf16.DecodeRune(r, rune(binary.LittleEndian.Uint16(raw[i:])))
				if r == utf8.RuneError {
					return nil, fail("unsupported_format", "invalid UTF-16 pair")
				}
			}
			buf.WriteRune(r)
		}
		raw = buf.Bytes()
	}
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, fail("unsupported_format", "invalid text encoding")
	}
	return bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}), nil
}

type visit func([]string) error

func scan(m snapshot.Manifest, raw []byte, fn visit) (Index, error) {
	e := editions[m.Input.File]
	if m.Profile != nil {
		e = edition{kind: "pack-table", month: m.DeclaredMonth, year: m.Profile.Edition}
	}
	if m.Transform == weather.Version {
		e = edition{kind: "xema"}
	}
	idx := Index{Kind: e.kind, Year: e.year}
	if len(raw) > tableByteLimit(m) {
		return idx, fail("budget_exceeded", "source file too large")
	}
	if HasItineraryRepeat(m) {
		clean, err := removeItineraryRepeat(raw)
		if err != nil {
			return idx, err
		}
		raw = clean
	}
	data, err := decodeText(raw, e.kind == "agenda")
	if err != nil {
		return idx, err
	}
	var next func() ([]string, error)
	switch {
	case m.Profile != nil && m.Transform != weather.Version:
		p := m.Profile
		idx.Columns = p.Columns
		if strings.HasSuffix(m.Input.File, ".geojson") {
			next, err = geoRecords(data, p)
			if err != nil {
				return idx, err
			}
		} else if strings.HasSuffix(m.Input.File, ".json") {
			next, err = records(data, idx.Columns, true)
			if err != nil {
				return idx, err
			}
		} else {
			r := csv.NewReader(bytes.NewReader(data))
			if p.Delimiter != "" {
				r.Comma = rune(p.Delimiter[0])
			}
			if head, err := r.Read(); err != nil || !slices.Equal(head, p.Columns) {
				return idx, fail("schema_changed", "CSV header differs from the pack")
			}
			r.ReuseRecord = true
			next = r.Read
		}
	case headers[e.kind] != "":
		r := csv.NewReader(bytes.NewReader(data))
		head, err := r.Read()
		if err != nil || !slices.Equal(head, strings.Split(headers[e.kind], ",")) {
			return idx, fail("schema_changed", "unexpected CSV columns")
		}
		idx.Columns = head
		r.ReuseRecord = true
		next = r.Read
		if e.kind == "agenda" {
			// Only listing, district, position and date fields. The attribute rows
			// can contain contact details that should never be in tool output.
			chosen := []int{0, 1, 3, 13, 15, 17, 34, 35, 36, 37, 38, 39}
			idx.Columns = project(head, chosen)
			next = func() ([]string, error) {
				row, err := r.Read()
				if err != nil {
					return nil, err
				}
				return project(row, chosen), nil
			}
		}
	case jsonFields[e.kind] != "":
		idx.Columns = strings.Split(jsonFields[e.kind], ",")
		next, err = records(data, idx.Columns, false)
		if err != nil {
			return idx, err
		}
	default:
		var rows [][]string
		if e.kind == "ckan" || e.kind == "socrata" {
			idx.Columns, rows, err = metadata(data, e)
		} else {
			idx.Columns, rows, err = special(e.kind, data)
		}
		if err != nil {
			return idx, fail("schema_changed", "invalid "+e.kind+" record structure")
		}
		next = func() ([]string, error) {
			if len(rows) == 0 {
				return nil, io.EOF
			}
			row := rows[0]
			rows = rows[1:]
			return row, nil
		}
	}
	idx.Empty = make([]int, len(idx.Columns))
	for {
		row, err := next()
		if err == io.EOF {
			break
		}
		if err != nil || len(row) != len(idx.Columns) {
			return idx, fail("schema_changed", fmt.Sprintf("invalid source record %d", idx.Rows+1))
		}
		if idx.Rows >= 2500000 {
			return idx, fail("budget_exceeded", "table row limit exceeded")
		}
		if !e.valid(row) || m.Profile != nil && m.Transform != weather.Version && !validPackRow(m.Profile, m.DeclaredMonth, row) {
			return idx, fail("schema_changed", fmt.Sprintf("invalid %s record or edition at row %d", e.kind, idx.Rows+1))
		}
		for i, v := range row {
			if len(v) > 384<<10 {
				return idx, fail("budget_exceeded", "source cell too large")
			}
			if v == "" {
				idx.Empty[i]++
			}
		}
		idx.Rows++
		if fn != nil {
			if err := fn(row); err != nil {
				return idx, err
			}
		}
	}
	if idx.Rows == 0 {
		return idx, fail("outside_coverage", "no source records")
	}
	return idx, nil
}

func project(row []string, index []int) []string {
	out := make([]string, len(index))
	for i, j := range index {
		out[i] = row[j]
	}
	return out
}

func (e edition) valid(row []string) bool {
	switch e.kind {
	case "travel", "traffic":
		i := 1
		if e.kind == "travel" {
			i = 2
		}
		stamp := row[i]
		if len(stamp) != 14 || stamp[:4] != e.month[:4] || stamp[4:6] != e.month[5:] {
			return false
		}
		if _, err := time.Parse("20060102150405", stamp); err != nil {
			return false
		}
		for j, v := range row {
			if e.kind == "travel" && j >= 6 && v == "" {
				continue
			}
			if _, err := strconv.ParseInt(v, 10, 64); err != nil {
				return false
			}
		}
		return true
	case "city-air":
		m, err := strconv.Atoi(row[7])
		d, err2 := time.Parse("2006-1-2", row[6]+"-"+row[7]+"-"+row[8])
		return err == nil && err2 == nil && int(d.Month()) == m && d.Format("2006-01") == e.month
	case "culture":
		d, err := time.Parse("2006-01-02T15:04:05", row[1])
		return row[0] != "" && err == nil && (e.year == "" || d.Format("2006") == e.year) && (e.month == "" || d.Format("2006-01") == e.month)
	case "air-summary":
		_, err := strconv.ParseUint(row[6], 10, 64)
		return row[0] != "" && row[4] != "" && err == nil
	case "gauge-sites", "road-map", "stations", "variables", "agenda":
		return strings.TrimSpace(row[0]) != ""
	case "festivities":
		return row[11] == e.year
	case "merce":
		return row[1] == e.year
	case "incidents":
		return row[6] == e.year && validMonth(row[7])
	case "gauge-values":
		return row[0] == e.year && validMonth(row[2])
	case "passengers", "vessels":
		return row[0] == e.year && len(row[1]) == 6 && row[1][:4] == e.year && validMonth(row[1][4:])
	case "electricity":
		_, err := time.Parse(time.DateOnly, row[1])
		return row[0] == e.year && err == nil && strings.HasPrefix(row[1], e.year)
	case "local", "region":
		_, err := time.Parse("2006-01-02T15:04:05", row[1])
		return err == nil && row[0] == e.year && strings.HasPrefix(row[1], e.year+"-")
	case "auditoriums", "concerts", "grec", "festivals":
		return row[0] == e.year
	}
	return true
}

func validMonth(s string) bool {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return err == nil && n > 0 && n <= 12
}

// Reject extra and duplicate keys. Socrata omits fields on some records.
func records(data []byte, cols []string, generic bool) (func() ([]string, error), error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	take := func(c json.Delim) bool { v, e := d.Token(); return e == nil && v == c }
	bad := fail("schema_changed", "expected flat JSON records with registered columns")
	if !take('[') {
		return nil, bad
	}
	return func() ([]string, error) {
		if !d.More() {
			if !take(']') || d.Decode(new(json.RawMessage)) != io.EOF {
				return nil, bad
			}
			return nil, io.EOF
		}
		if !take('{') {
			return nil, bad
		}
		row := make([]string, len(cols))
		seen := make([]bool, len(cols))
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			i := slices.Index(cols, name)
			if err != nil || !ok || i < 0 || seen[i] {
				return nil, bad
			}
			if generic {
				v, err := d.Token()
				if err != nil {
					return nil, bad
				}
				switch v := v.(type) {
				case nil:
				case string:
					row[i] = v
				case json.Number:
					row[i] = v.String()
				case bool:
					row[i] = strconv.FormatBool(v)
				default:
					return nil, bad
				}
			} else if d.Decode(&row[i]) != nil {
				return nil, bad
			}
			seen[i] = true
		}
		if !take('}') || (!generic && row[0] == "") || (generic && slices.Contains(seen, false)) {
			return nil, bad
		}
		return row, nil
	}, nil
}

func metadata(data []byte, e edition) ([]string, [][]string, error) {
	bad := fail("schema_changed", "expected publisher metadata for this dataset")
	if len(data) > 2<<20 || !uniqueKeys(json.NewDecoder(bytes.NewReader(data)), 0, nil, false) {
		return nil, nil, bad
	}
	var rows [][]string
	if e.kind == "ckan" {
		var obj struct {
			Success bool
			Result  struct {
				ID        string
				Resources []struct {
					ID, Name, Format, Created string
					Updated                   string `json:"last_modified"`
				}
			}
		}
		if json.Unmarshal(data, &obj) != nil || !obj.Success || obj.Result.ID != e.id {
			return nil, nil, bad
		}
		for _, r := range obj.Result.Resources {
			if r.ID == "" || r.Name == "" {
				return nil, nil, bad
			}
			rows = append(rows, []string{r.ID, r.Name, r.Format, r.Created, r.Updated})
		}
		return []string{"id", "name", "format", "created", "last_modified"}, rows, nil
	}
	var obj struct {
		ID      string
		Columns []struct{ FieldName, Name, DataTypeName, Description string }
	}
	if json.Unmarshal(data, &obj) != nil || obj.ID != e.id {
		return nil, nil, bad
	}
	for _, r := range obj.Columns {
		if r.FieldName == "" || r.DataTypeName == "" {
			return nil, nil, bad
		}
		rows = append(rows, []string{r.FieldName, r.Name, r.DataTypeName, r.Description})
	}
	return []string{"fieldName", "name", "dataTypeName", "description"}, rows, nil
}

// Visit streams full source rows after byte verification. The visitor must
// copy cells it needs to keep. Existing XEMA snapshots also expose raw flags.
func Visit(m snapshot.Manifest, index, raw []byte, fn func([]string) error) (Index, error) {
	if m.Transform == weather.Version {
		if _, err := weather.Decode(m, index); err != nil {
			return Index{}, err
		}
		return scan(m, raw, fn)
	}
	want, err := Decode(m, index)
	if err != nil {
		return Index{}, err
	}
	got, err := scan(m, raw, fn)
	if err == nil && !reflect.DeepEqual(got, want) {
		return Index{}, fail("schema_changed", "replayed table disagrees with index")
	}
	return got, err
}

func Columns(m snapshot.Manifest, index []byte) ([]string, error) {
	if m.Transform == weather.Version {
		return strings.Split(jsonFields["xema"], ","), nil
	}
	i, err := Decode(m, index)
	return i.Columns, err
}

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
