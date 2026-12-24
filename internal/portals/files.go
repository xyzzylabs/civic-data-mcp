package portals

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func checkFields(fields []Field, q Request) error {
	names := map[string]bool{}
	for _, f := range fields {
		if f.Name == "" || names[f.Name] {
			return fail("schema_changed", "blank or repeated field name")
		}
		names[f.Name] = true
	}
	for _, k := range q.Columns {
		if !names[k] {
			return fail("invalid_request", "unknown projection column")
		}
	}
	for k := range q.Filters {
		if !names[k] {
			return fail("invalid_request", "unknown filter column")
		}
	}
	return nil
}

// For complete files, apply exact scalar equality before slicing or projection.
// Missing values never compare equal to an empty string.
func pageRows(rows []map[string]any, fields []Field, q Request) (Result, error) {
	if err := checkFields(fields, q); err != nil {
		return Result{}, err
	}
	var out Result
	total := 0
next:
	for _, row := range rows {
		if row == nil {
			return Result{}, fail("schema_changed", "expected an object for every row")
		}
		for k, v := range q.Filters {
			x := row[k]
			switch x.(type) {
			case nil:
				continue next
			case string, json.Number, float64, int, int64, bool:
				if fmt.Sprint(x) != v {
					continue next
				}
			default:
				return Result{}, fail("invalid_request", "use scalar filter columns")
			}
		}
		total++
		if total <= q.Offset || len(out.Rows) >= q.Limit {
			continue
		}
		if len(q.Columns) > 0 {
			selected := map[string]any{}
			for _, k := range q.Columns {
				selected[k] = row[k]
			}
			row = selected
		}
		out.Rows = append(out.Rows, row)
	}
	out.Total = count(total)
	out.More = total > q.Offset+len(out.Rows)
	return out, nil
}

func fileRows(b []byte, format string, q Request) (Result, error) {
	return decodeFile(b, format, q, 100000, 500000, false)
}

// LocalTable shares the portal file decoders. Only operator-imported files
// use the larger budgets. No HTTP endpoint can opt into them.
func LocalTable(b []byte, format string, columns []string) (Result, error) {
	const rows = 500000
	return decodeFile(b, format, Request{Limit: rows, Columns: columns}, rows, 4000000, true)
}

// AOC sometimes emits another UTF-8 BOM before the next quoted numeric _id.
// Such a prefix is invalid CSV. Do not remove marks within data fields.
var aocChunkStart = regexp.MustCompile("^\ufeff" + `"[0-9]+","`)

func decodeFile(b []byte, format string, q Request, maxRows, maxCells int, local bool) (Result, error) {
	aocChunks := q.Portal == "aoc" && bytes.HasPrefix(b, []byte("\ufeff"+`"_id","`))
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	mode := strings.ToLower(strings.TrimSpace(format))
	var fields []Field
	var rows []map[string]any
	var note string
	switch mode {
	case "csv", "tsv", "text/csv":
		mode = "csv"
		if !utf8.Valid(b) {
			// Older local exports use the single-byte Western European code page.
			const extra = "€�‚ƒ„…†‡ˆ‰Š‹Œ�Ž��‘’“”•–—˜™š›œ�žŸ"
			conversion := []rune(extra)
			var s strings.Builder
			for _, c := range b {
				r := rune(c)
				if c >= 128 && c < 160 {
					r = conversion[c-128]
					if r == '�' {
						return Result{}, fail("schema_changed", "unsupported file encoding")
					}
				}
				s.WriteRune(r)
			}
			b = []byte(s.String())
			note = "Decoded non-UTF-8 CSV using Windows-1252."
		}
		if bytes.IndexByte(b, 0) >= 0 || bytes.HasPrefix(bytes.TrimSpace(b), []byte("<")) {
			return Result{}, fail("schema_changed", "expected CSV text")
		}
		reader := func(delim rune) *csv.Reader { r := csv.NewReader(bytes.NewReader(b)); r.Comma = delim; return r }
		var csvReader *csv.Reader
		var header []string
		for _, sep := range []rune{',', ';', '\t', '|'} {
			r := reader(sep)
			h, err := r.Read()
			if err == nil && len(h) > len(header) {
				csvReader = r
				header = h
			}
		}
		if len(header) < 2 || len(header) > 512 {
			return Result{}, fail("schema_changed", "expected 2 to 512 CSV fields")
		}
		// Two Girona semicolon exports append one empty cell to the header
		// alone. Accept it only if every data record has exactly the named
		// columns. Never discard an actual cell or relax the field budget.
		gironaExtra := q.Portal == "girona" && csvReader.Comma == ';' && len(header) >= 3 && strings.TrimSpace(header[len(header)-1]) == ""
		if gironaExtra {
			header = header[:len(header)-1]
			csvReader.FieldsPerRecord = len(header)
		}
		for _, key := range header {
			fields = append(fields, Field{Name: strings.TrimSpace(key), Type: "text"})
		}
		if err := checkFields(fields, q); err != nil {
			return Result{}, err
		}
		var indices []int
		for i, f := range fields {
			if !local || len(q.Columns) == 0 || slices.Contains(q.Columns, f.Name) {
				indices = append(indices, i)
			}
		}
		csvReader.ReuseRecord = true
		for {
			// AOC exports can concatenate batches of 100 data records.
			// Only inspect the next record boundary reported by the parser.
			if aocChunks && csvReader.Comma == ',' && len(rows) > 0 && len(rows)%100 == 0 {
				tail := b[csvReader.InputOffset():]
				if aocChunkStart.Match(tail) {
					b = tail[len("\ufeff"):]
					csvReader = reader(',')
					csvReader.FieldsPerRecord = len(header)
					csvReader.ReuseRecord = true
					note = "Skipped extra UTF-8 byte order marks at AOC CSV batch boundaries."
				}
			}
			rec, err := csvReader.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return Result{}, fail("schema_changed", "malformed CSV or inconsistent column count")
			}
			if len(rows) >= maxRows || (len(rows)+1)*len(indices) > maxCells {
				return Result{}, fail("budget_exceeded", "CSV exceeds the row or cell budget")
			}
			row := make(map[string]any, len(indices))
			for _, j := range indices {
				row[fields[j].Name] = rec[j]
			}
			rows = append(rows, row)
		}
		if gironaExtra {
			if len(rows) == 0 {
				return Result{}, fail("schema_changed", "cannot verify the width of a CSV with a blank final header")
			}
			note = strings.TrimSpace(note + " Ignored one trailing blank header in Girona CSV. Every data row has exactly the named columns.")
		}
	case "json", "geojson", "application/json", "application/geo+json":
		b = bytes.TrimSpace(b)
		if !tabular.UniqueJSON(b) {
			return Result{}, fail("schema_changed", "invalid JSON or repeated keys")
		}
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		if len(b) > 0 && b[0] == '[' {
			mode = "json"
			if d.Decode(&rows) != nil {
				return Result{}, fail("schema_changed", "expected a JSON array of records")
			}
		} else {
			var fc struct {
				Type     string
				CRS      json.RawMessage
				Features []struct {
					CRS        json.RawMessage
					Type       string
					Properties map[string]any
					Geometry   any
				}
			}
			if d.Decode(&fc) != nil || fc.Type != "FeatureCollection" || fc.Features == nil {
				return Result{}, fail("schema_changed", "expected a GeoJSON feature collection")
			}
			mode = "geojson"
			// Flattening discards CRS declarations inherited from a feature
			// or collection. Do not silently reinterpret those coordinates.
			geometryRequested := len(q.Columns) == 0 || slices.Contains(q.Columns, "geometry")
			collectionOK := geoJSONParentCRS(fc.CRS)
			for _, f := range fc.Features {
				if _, dup := f.Properties["geometry"]; dup || f.Type != "Feature" || f.Properties == nil {
					return Result{}, fail("schema_changed", "invalid GeoJSON feature or conflicting geometry")
				}
				if geometryRequested && f.Geometry != nil {
					geom, _ := f.Geometry.(map[string]any)
					crs, declared := geom["crs"]
					if !collectionOK || !geoJSONParentCRS(f.CRS) || declared && !GeoJSONWGS84(crs) {
						return Result{}, fail("schema_changed", "unsupported or unknown GeoJSON CRS. Select non-geometry columns or supply WGS84 GeoJSON.")
					}
				}
				f.Properties["geometry"] = f.Geometry
				rows = append(rows, f.Properties)
			}
		}
		keys := map[string]bool{}
		cells := 0
		for _, r := range rows {
			for k := range r {
				keys[k] = true
				cells++
			}
		}
		if len(keys) > 512 || len(rows) > maxRows || cells > maxCells || local && len(rows)*len(q.Columns) > maxCells {
			return Result{}, fail("budget_exceeded", "JSON exceeds the row, column or cell budget")
		}
		for k := range keys {
			fields = append(fields, Field{Name: k})
		}
		sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
	default:
		return Result{}, fail("unsupported_format", "expected CSV, JSON or GeoJSON")
	}
	if local && mode == "csv" {
		// The decoder retained only the selected cells. Avoid a second copy.
		q.Columns = nil
	}
	out, err := pageRows(rows, fields, q)
	out.Datasets = []Dataset{{Fields: fields}}
	out.Mode = mode
	out.Note = note
	return out, err
}

// GeoJSONWGS84 recognizes explicit legacy declarations. Do not follow CRS
// links or infer the coordinate system from the range of coordinate values.
// https://geojson.org/geojson-spec.html#coordinate-reference-system-objects
// https://www.rfc-editor.org/rfc/rfc7946#section-4 (accessed 2026-12-23).
func GeoJSONWGS84(crs any) bool {
	obj, _ := crs.(map[string]any)
	props, _ := obj["properties"].(map[string]any)
	switch obj["type"] {
	case "name":
		name, _ := props["name"].(string)
		switch strings.ToUpper(strings.TrimSpace(name)) {
		case "OGC:CRS84", "CRS84", "URN:OGC:DEF:CRS:OGC:1.3:CRS84", "URN:OGC:DEF:CRS:OGC::CRS84",
			"WGS84", "WGS 84", "EPSG:4326", "URN:OGC:DEF:CRS:EPSG::4326",
			"HTTP://WWW.OPENGIS.NET/DEF/CRS/EPSG/0/4326", "HTTPS://WWW.OPENGIS.NET/DEF/CRS/EPSG/0/4326":
			return true
		}
	case "EPSG":
		switch props["code"] {
		case json.Number("4326"), float64(4326), "4326":
			return true
		}
	}
	return false
}

func geoJSONParentCRS(raw json.RawMessage) bool {
	// An absent member inherits the parent or RFC 7946 default. Explicit null
	// means no coordinate reference system can be assumed.
	var crs any
	return raw == nil || json.Unmarshal(raw, &crs) == nil && GeoJSONWGS84(crs)
}
