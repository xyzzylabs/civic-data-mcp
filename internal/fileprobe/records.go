package fileprobe

import (
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
)

// Records inspects bounded bytes only. Counts refer to complete observations
// actually parsed, never a publisher total or an extrapolation from a prefix.
// No labels, field values, markup or addresses are returned.
func Records(data []byte, kind string, complete bool) (level string, count int, reason string) {
	if len(data) > 2<<20 || !complete && len(data) > 128<<10 {
		return "review", 0, "size_limit"
	}
	if kind == "csv" && len(data) >= 2 && (bytes.Equal(data[:2], []byte{0xff, 0xfe}) || bytes.Equal(data[:2], []byte{0xfe, 0xff})) {
		decoded, ok := csvUTF16(data, complete)
		if !ok {
			return "review", 0, "invalid_utf16"
		}
		data = decoded
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !complete {
		// A range may end inside the last encoded rune.
		for i := len(data) - 1; i >= max(0, len(data)-utf8.UTFMax); i-- {
			if utf8.RuneStart(data[i]) {
				if !utf8.FullRune(data[i:]) {
					data = data[:i]
				}
				break
			}
		}
	}
	// XML can declare an encoding. Let the decoder enforce the declaration
	// and reject unknown charsets rather than guessing from the payload.
	if kind == "xml" || kind == "wms" || kind == "wmts" {
		return xmlRecords(data, kind, complete)
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "review", 0, "invalid_text"
	}
	start := bytes.TrimSpace(data)
	if len(start) == 0 {
		return "review", 0, "no_payload"
	}
	if probeError.Match(start) {
		return "review", 0, "error_response"
	}
	switch kind {
	case "csv":
		return csvRecords(data, complete)
	case "json", "geojson":
		return jsonRecords(data, kind == "geojson", complete)
	case "ics":
		return calendarRecords(data, complete)
	case "txt":
		if bytes.ContainsAny(start[:1], "<{[") || bytes.HasPrefix(start, []byte("%PDF-")) || bytes.IndexFunc(data, func(r rune) bool { return unicode.IsControl(r) && r != '\t' && r != '\r' && r != '\n' }) >= 0 {
			return "review", 0, "unexpected_text"
		}
		// With no record contract a passage of text proves no row count.
		return "structure", 0, "plain_text"
	default:
		return "review", 0, "unsupported_kind"
	}
}

var probeError = regexp.MustCompile(`(?i)^(?:<!doctype\s+html|<html\b|<head\b|<body\b|(?:http/\S+\s+)?[45][0-9]{2}\s+[a-z]|not found\b|forbidden\b|unauthorized\b|access denied\b|too many requests\b|service unavailable\b|error(?:\s|:|$|[,;]\s*(?:message|code)\b)|invalid (?:request|token)\b)`)

// The byte order must be explicit. Only a prefix can end in a partial rune.
func csvUTF16(data []byte, complete bool) ([]byte, bool) {
	var order binary.ByteOrder = binary.BigEndian
	if data[0] == 0xff {
		order = binary.LittleEndian
	}
	data = data[2:]
	if complete && len(data)%2 != 0 {
		return nil, false
	}
	var b bytes.Buffer
	for len(data) >= 2 {
		r := rune(order.Uint16(data))
		data = data[2:]
		if utf16.IsSurrogate(r) {
			if r > 0xdbff {
				return nil, false
			}
			if len(data) < 2 {
				if complete {
					return nil, false
				}
				break
			}
			r = utf16.DecodeRune(r, rune(order.Uint16(data)))
			if r == utf8.RuneError {
				return nil, false
			}
			data = data[2:]
		}
		b.WriteRune(r)
	}
	return b.Bytes(), true
}

func csvRecords(data []byte, complete bool) (string, int, string) {
	if !complete {
		// A newline in a quoted cell cannot terminate the sampled record.
		quoted, end := false, 0
		for i, c := range data {
			if c == '"' {
				quoted = !quoted
			}
			if c == '\n' && !quoted {
				end = i + 1
			}
		}
		if end == 0 {
			return "review", 0, "insufficient_prefix"
		}
		data = data[:end]
	}
	checked := payloadcheck.Check(data, "csv", true, nil)
	if !checked.Valid {
		reason := checked.Reasons[0]
		if reason == "no_data_rows" {
			if complete {
				return "empty", 0, "header_only"
			}
			return "structure", 0, "csv_header"
		}
		return "review", 0, reason
	}
	sep, offset, _ := payloadcheck.CSVLayout(data)
	r := csv.NewReader(bytes.NewReader(data[offset:]))
	r.Comma = sep
	r.ReuseRecord = true
	_, _ = r.Read()
	for i := 0; i < checked.Rows; i++ {
		fields, err := r.Read()
		populated := false
		for _, field := range fields {
			if strings.TrimSpace(field) != "" {
				populated = true
				break
			}
		}
		if !populated || err != nil {
			return "review", 0, "invalid_csv_record"
		}
	}
	return "rows", checked.Rows, "csv_records"
}

type recordStream struct {
	dec        *json.Decoder
	n          int
	found      bool
	geo        bool
	collection bool
}

var invalidRecords = errors.New("invalid records")

func jsonRecords(data []byte, geo, complete bool) (string, int, string) {
	s := recordStream{dec: json.NewDecoder(bytes.NewReader(data)), geo: geo}
	s.dec.UseNumber()
	first, err := s.dec.Token()
	if err != nil {
		return "review", 0, "invalid_json"
	}
	switch first {
	case json.Delim('['):
		if geo {
			return "review", 0, "expected_feature_collection"
		}
		err = s.array(false)
	case json.Delim('{'):
		err = s.object(0)
	default:
		return "review", 0, "unsupported_json"
	}
	if err == nil {
		if _, extra := s.dec.Token(); extra != io.EOF {
			return "review", 0, "trailing_json"
		}
	} else if complete || !jsonCut(err) {
		return "review", 0, "invalid_json"
	}
	if !s.found || s.geo != s.collection {
		return "review", 0, "unrecognized_records"
	}
	if s.n > 0 {
		return "rows", s.n, "json_records"
	}
	if complete {
		return "empty", 0, "empty_array"
	}
	return "structure", 0, "array_only"
}

func jsonCut(err error) bool {
	// Decoder.Token reports a SyntaxError at some exact token boundaries.
	var syntax *json.SyntaxError
	return err == io.EOF || err == io.ErrUnexpectedEOF ||
		errors.As(err, &syntax) && syntax.Error() == "unexpected end of JSON input"
}

func (s *recordStream) object(depth int) error {
	if depth > 4 {
		return invalidRecords
	}
	seen := map[string]bool{}
	for s.dec.More() {
		key, err := s.dec.Token()
		if err != nil {
			return err
		}
		name, ok := key.(string)
		name = strings.ToLower(name)
		if !ok || seen[name] {
			return invalidRecords
		}
		seen[name] = true
		switch name {
		case "records", "results", "rows", "items", "features", "stations", "data", "result", "observations", "elements", "authentication_methods", "seleccions", "locations", "listadums", "zonadum":
			first, err := s.dec.Token()
			if err != nil {
				return err
			}
			if first == json.Delim('{') && (name == "data" || name == "result" || name == "results" || name == "listadums") {
				if err = s.object(depth + 1); err != nil {
					return err
				}
			} else if first == json.Delim('[') {
				if err = s.array(name == "features"); err != nil {
					return err
				}
			} else {
				return invalidRecords
			}
		default:
			var field json.RawMessage
			if err = s.dec.Decode(&field); err != nil {
				return err
			}
			switch name {
			case "error", "errors", "exception", "fault":
				if string(field) != "null" && string(field) != "false" && string(field) != "[]" {
					return invalidRecords
				}
			case "success":
				if string(field) != "true" {
					return invalidRecords
				}
			case "status":
				if failedStatus(field) {
					return invalidRecords
				}
			case "type":
				if string(field) == `"FeatureCollection"` {
					s.collection = true
				}
			}
		}
	}
	_, err := s.dec.Token()
	return err
}

func (s *recordStream) array(features bool) error {
	if s.found || s.geo && !features {
		return invalidRecords
	}
	s.found = true
	s.geo = features
	for s.dec.More() {
		var raw json.RawMessage
		if err := s.dec.Decode(&raw); err != nil {
			return err
		}
		if !jsoncheck.UniqueJSON(raw) || !jsonObservation(raw, features) {
			return invalidRecords
		}
		s.n++
	}
	_, err := s.dec.Token()
	return err
}

func failedStatus(raw []byte) bool {
	status := strings.ToLower(strings.Trim(string(raw), `"`))
	return status == "error" || status == "failed" || status == "failure" ||
		len(status) == 3 && (status[0] == '4' || status[0] == '5')
}

func jsonObservation(raw []byte, feature bool) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || len(obj) == 0 {
		return false
	}
	if feature {
		g, hasGeometry := obj["geometry"]
		p, hasProperties := obj["properties"]
		if string(obj["type"]) != `"Feature"` || !hasGeometry || !hasProperties || string(p) != "null" && p[0] != '{' {
			return false
		}
		if string(g) == "null" {
			return p[0] == '{' && len(bytes.TrimSpace(p[1:len(p)-1])) > 0
		}
		var geometry map[string]any
		return json.Unmarshal(g, &geometry) == nil && validGeometry(geometry)
	}
	populated := false
	for name, value := range obj {
		switch strings.ToLower(name) {
		case "error", "errors", "exception", "fault":
			if string(value) != "null" && string(value) != "false" && string(value) != "[]" {
				return false
			}
			continue
		case "status":
			if failedStatus(value) {
				return false
			}
			continue
		case "success":
			if string(value) == "false" {
				return false
			}
			continue
		case "message", "code", "detail":
			continue
		}
		if strings.TrimSpace(name) != "" && string(value) != "null" && string(value) != `""` && string(value) != "[]" && string(value) != "{}" {
			populated = true
		}
	}
	return populated
}

// Check coordinate nesting and numeric positions, not CRS or topology.
func validGeometry(geometry map[string]any) bool {
	kind, _ := geometry["type"].(string)
	depth := 0
	switch kind {
	case "Point":
	case "LineString", "MultiPoint":
		depth = 1
	case "Polygon", "MultiLineString":
		depth = 2
	case "MultiPolygon":
		depth = 3
	case "GeometryCollection":
		items, _ := geometry["geometries"].([]any)
		for _, item := range items {
			child, _ := item.(map[string]any)
			if !validGeometry(child) {
				return false
			}
		}
		return len(items) > 0
	default:
		return false
	}
	return coordinates(geometry["coordinates"], depth)
}

func coordinates(value any, depth int) bool {
	items, _ := value.([]any)
	for _, item := range items {
		if depth > 0 {
			if !coordinates(item, depth-1) {
				return false
			}
		} else if _, ok := item.(float64); !ok {
			return false
		}
	}
	return len(items) > 0 && (depth > 0 || len(items) >= 2)
}

func xmlField(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Space == "" && a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func forecastEntry(t xml.StartElement) bool {
	_, e := time.Parse("02-01-2006", xmlField(t, "data"))
	lo, a := strconv.Atoi(xmlField(t, "tempmin"))
	hi, b := strconv.Atoi(xmlField(t, "tempmax"))
	return e == nil && a == nil && b == nil && lo <= hi
}

func xmlRecords(data []byte, kind string, complete bool) (string, int, string) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(name string, body io.Reader) (io.Reader, error) {
		if !strings.EqualFold(name, "ISO-8859-1") {
			return nil, invalidRecords
		}
		raw, e := io.ReadAll(body)
		if e != nil {
			return nil, e
		}
		var decoded strings.Builder
		for _, ch := range raw {
			decoded.WriteRune(rune(ch))
		}
		return strings.NewReader(decoded.String()), nil
	}
	depth, record, rows := 0, 0, 0
	var root string
	var content, service, layer, children, closed bool
	forecast := 0
	var area bool
	for {
		token, err := d.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			var syntax *xml.SyntaxError
			if !complete && errors.As(err, &syntax) && strings.Contains(syntax.Msg, "unexpected EOF") {
				break
			}
			return "review", 0, "invalid_xml"
		}
		switch t := token.(type) {
		case xml.Directive:
			return "review", 0, "xml_directive"
		case xml.StartElement:
			if closed || depth >= 48 {
				return "review", 0, "invalid_xml"
			}
			depth++
			name := strings.ToLower(t.Name.Local)
			switch name {
			case "html", "body", "exceptionreport", "serviceexceptionreport", "serviceexception", "exception", "error", "fault":
				return "review", 0, "error_response"
			}
			if depth == 1 {
				root = name
				service = strings.HasSuffix(root, "capabilities")
				wms := root == "wms_capabilities" || root == "wmt_ms_capabilities"
				wmts := root == "capabilities" && strings.Contains(t.Name.Space, "wmts")
				if kind == "wms" && !wms || kind == "wmts" && !wmts {
					return "review", 0, "wrong_service"
				}
				continue
			}
			children = true
			if service {
				if name == "layer" || name == "featuretype" || name == "operationsmetadata" {
					layer = true
				}
				continue
			}
			if root == "smc" && depth == 2 && name == "prediccio" {
				area = strings.TrimSpace(xmlField(t, "idcomarca")) != ""
			}
			if name == "prediccion" || name == "prediccio" {
				forecast = depth
			}
			if record == 0 {
				switch name {
				case "row", "record", "item", "entity", "entitat", "station", "observacion", "observation", "featuremember", "entry", "registre":
					record = depth
				case "member":
					if root == "featurecollection" {
						record = depth
					}
				case "variable":
					if root == "smc" && depth == 3 && forecast == 2 && area && forecastEntry(t) {
						record = depth
						content = true
					}
				case "dia":
					if forecast > 0 {
						record = depth
					}
				}
			}
		case xml.CharData:
			if len(bytes.TrimSpace(t)) > 0 {
				if depth == 0 {
					return "review", 0, "invalid_xml"
				}
				children = true
				if record > 0 {
					if probeError.Match(bytes.TrimSpace(t)) && record == depth {
						return "review", 0, "error_response"
					}
					content = true
				}
			}
		case xml.EndElement:
			if depth == 2 {
				area = false
			}
			if depth == forecast {
				forecast = 0
			}
			if record == depth {
				if !content {
					return "review", 0, "empty_xml_record"
				}
				record, content = 0, false
				rows++
			}
			depth--
			closed = depth == 0
		}
	}
	if root == "" || complete && !closed {
		return "review", 0, "invalid_xml"
	}
	if service {
		if !layer {
			return "review", 0, "incomplete_capabilities"
		}
		return "structure", 0, "service_capabilities"
	}
	if rows > 0 {
		if root == "smc" {
			return "rows", rows, "xml_forecast_entries"
		}
		return "rows", rows, "xml_records"
	}
	if complete && closed && !children && (root == "listrecords" || root == "rows" || root == "records" || root == "items" || root == "featurecollection") {
		return "empty", 0, "empty_xml_collection"
	}
	if closed {
		return "structure", 0, "xml_document"
	}
	return "review", 0, "insufficient_prefix"
}

func eventDate(value string) bool {
	layout := "20060102"
	if len(value) > len(layout) {
		layout = "20060102T150405"
		value = strings.TrimSuffix(value, "Z")
	}
	_, err := time.Parse(layout, value)
	return len(value) == len(layout) && err == nil
}

func calendarRecords(data []byte, complete bool) (string, int, string) {
	if !complete {
		data = data[:bytes.LastIndexByte(data, '\n')+1]
	}
	var started, ended, event, uid, start bool
	count := 0
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		s := strings.TrimSuffix(string(line), "\r")
		if s == "" {
			continue
		}
		if ended {
			return "review", 0, "invalid_calendar"
		}
		if !started {
			if s != "BEGIN:VCALENDAR" {
				return "review", 0, "invalid_calendar"
			}
			started = true
			continue
		}
		switch s {
		case "BEGIN:VCALENDAR":
			return "review", 0, "invalid_calendar"
		case "BEGIN:VEVENT":
			if event {
				return "review", 0, "invalid_event"
			}
			event, uid, start = true, false, false
		case "END:VEVENT":
			if !event || !uid || !start {
				return "review", 0, "invalid_event"
			}
			count++
			event = false
		case "END:VCALENDAR":
			if event {
				return "review", 0, "invalid_event"
			}
			ended = true
		default:
			if !event {
				continue
			}
			field, value, _ := strings.Cut(s, ":")
			key, _, _ := strings.Cut(field, ";")
			switch key {
			case "UID":
				uid = strings.TrimSpace(value) != ""
			case "DTSTART":
				start = eventDate(value)
			}
		}
	}
	if !started || complete && !ended {
		return "review", 0, "invalid_calendar"
	}
	if count > 0 {
		return "rows", count, "calendar_events"
	}
	if ended && complete {
		return "empty", 0, "empty_calendar"
	}
	return "structure", 0, "calendar_header"
}
