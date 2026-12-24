package tabular

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Each profile accepts the observed export, not arbitrary content with the
// same extension. No HTML is rendered and no calendar rules are inferred.
func special(kind string, data []byte) (columns []string, rows [][]string, err error) {
	if len(data) > 4<<20 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, nil, fmt.Errorf("invalid or oversized special source")
	}
	switch kind {
	case "districts":
		return districtRows(data)
	case "holidays":
		return holidayRows(data)
	case "league":
		return leagueRows(data)
	default:
		return nil, nil, fmt.Errorf("unrecognized special source")
	}
}

// The district and fixture exports contain arrays of flat records. Validate
// keys before conversion to avoid silently replacing a duplicate property.
// Keep the original text for numbers, including leading zeroes in string IDs.
func specialRecords(data []byte, columns, integers, nullable []string) ([][]string, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	take := func(c json.Delim) bool { v, e := d.Token(); return e == nil && v == c }
	if !take('[') {
		return nil, fmt.Errorf("expected a JSON array")
	}
	var rows [][]string
	for d.More() {
		if len(rows) >= 4096 || !take('{') {
			return nil, fmt.Errorf("invalid or oversized record list")
		}
		row := make([]string, len(columns))
		seen := make([]bool, len(columns))
		for d.More() {
			k, e := d.Token()
			key, _ := k.(string)
			i := slices.Index(columns, key)
			if e != nil || i < 0 || seen[i] {
				return nil, fmt.Errorf("unknown or duplicate property in record %d", len(rows)+1)
			}
			seen[i] = true
			v, err := d.Token()
			if err != nil {
				return nil, fmt.Errorf("invalid field in record %d", len(rows)+1)
			}
			switch x := v.(type) {
			case nil:
				if !slices.Contains(nullable, key) {
					return nil, fmt.Errorf("missing required %s", key)
				}
			case json.Number:
				n, e := x.Int64()
				if !slices.Contains(integers, key) || e != nil || n < 0 {
					return nil, fmt.Errorf("invalid integer in %s", key)
				}
				row[i] = x.String()
			case string:
				if slices.Contains(integers, key) || strings.TrimSpace(x) == "" || strings.ContainsAny(x, "\x00\r\n<>") {
					return nil, fmt.Errorf("invalid text in %s", key)
				}
				row[i] = x
			default:
				return nil, fmt.Errorf("unexpected value type in %s", key)
			}
		}
		if !take('}') || slices.Contains(seen, false) {
			return nil, fmt.Errorf("incomplete record %d", len(rows)+1)
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 || !take(']') {
		return nil, fmt.Errorf("empty or incomplete record list")
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing data")
	}
	return rows, nil
}

func leagueRows(data []byte) ([]string, [][]string, error) {
	// Both saved .json files are HTML views of one HTML-escaped JSON array.
	const open = `<textarea rows="20">`
	const closeTag = "</textarea>"
	page := string(data)
	if !strings.HasPrefix(strings.TrimSpace(page), "<!DOCTYPE html>") || strings.Count(page, "<textarea") != 1 || strings.Count(page, closeTag) != 1 {
		return nil, nil, fmt.Errorf("expected a single fixture data field")
	}
	_, tail, found := strings.Cut(page, open)
	payload, rest, closed := strings.Cut(tail, closeTag)
	if !found || !closed || strings.Contains(payload, "<") || !strings.HasSuffix(strings.TrimSpace(rest), "</html>") {
		return nil, nil, fmt.Errorf("invalid fixture HTML")
	}
	columns := []string{"MatchNumber", "RoundNumber", "DateUtc", "Location", "HomeTeam", "AwayTeam", "Group", "HomeTeamScore", "AwayTeamScore", "Winner"}
	rows, err := specialRecords([]byte(html.UnescapeString(payload)), columns, []string{"MatchNumber", "RoundNumber", "HomeTeamScore", "AwayTeamScore"}, columns[6:])
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, row := range rows {
		dt, err := time.Parse("2006-01-02 15:04:05Z", row[2])
		validTime := err == nil && dt.Format("2006-01-02 15:04:05Z") == row[2]
		validTeams := (row[4] == "FC Barcelona") != (row[5] == "FC Barcelona")
		if !validTime || !validTeams || seen[row[0]] || row[0] == "0" || row[1] == "0" {
			return nil, nil, fmt.Errorf("invalid date, match identity or teams in league data")
		}
		seen[row[0]] = true
	}
	return columns, rows, nil
}

type districtRing [][2]float64
type districtPolygon []districtRing

// The downloaded JSON array stores WKT in two coordinate systems. Keep
// both original strings. Derive GeoJSON only from the WGS84 positions.
// This checks the coordinate and ring structure, not polygon topology.
func districtWKT(s string, wgs bool) (string, []districtPolygon, [4]float64, error) {
	var box [4]float64
	var polys []districtPolygon
	invalid := fmt.Errorf("invalid district WKT")
	consume := func(part string) bool {
		s = strings.TrimSpace(s)
		if !strings.HasPrefix(s, part) {
			return false
		}
		s = s[len(part):]
		return true
	}
	kind := "Polygon"
	if consume("MULTIPOLYGON") {
		kind = "MultiPolygon"
		if !consume("(") {
			return "", nil, box, invalid
		}
	} else if !consume("POLYGON") {
		return "", nil, box, invalid
	}
	for {
		if !consume("(") {
			return "", nil, box, invalid
		}
		var poly districtPolygon
		for {
			if !consume("(") {
				return "", nil, box, invalid
			}
			coords, tail, ok := strings.Cut(s, ")")
			if !ok {
				return "", nil, box, invalid
			}
			s = tail
			var ring districtRing
			for pair := range strings.SplitSeq(coords, ",") {
				parts := strings.Fields(pair)
				if len(parts) != 2 || strings.ContainsAny(pair, "_xX") {
					return "", nil, box, invalid
				}
				var point [2]float64
				for i, part := range parts {
					v, err := strconv.ParseFloat(part, 64)
					if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
						return "", nil, box, invalid
					}
					point[i] = v
					if len(polys)+len(poly)+len(ring) == 0 {
						box[i], box[i+2] = v, v
					}
					box[i] = min(box[i], v)
					box[i+2] = max(box[i+2], v)
				}
				if wgs && (point[0] < 2 || point[0] > 3 || point[1] < 41 || point[1] > 42) {
					return "", nil, box, fmt.Errorf("district coordinates outside Barcelona bounds")
				}
				ring = append(ring, point)
			}
			if len(ring) < 4 || ring[0] != ring[len(ring)-1] {
				return "", nil, box, invalid
			}
			poly = append(poly, ring)
			if !consume(",") {
				break
			}
		}
		if !consume(")") {
			return "", nil, box, invalid
		}
		polys = append(polys, poly)
		if kind == "Polygon" || !consume(",") {
			break
		}
	}
	if (kind == "MultiPolygon" && !consume(")")) || strings.TrimSpace(s) != "" {
		return "", nil, box, invalid
	}
	return kind, polys, box, nil
}

func districtRows(data []byte) ([]string, [][]string, error) {
	columns := []string{"Codi_Districte", "nom_districte", "geometria_etrs89", "geometria_wgs84"}
	rows, err := specialRecords(data, columns, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for i, row := range rows {
		id, err := strconv.Atoi(row[0])
		if err != nil || id <= 0 || id > 99 || fmt.Sprintf("%02d", id) != row[0] || seen[row[0]] {
			return nil, nil, fmt.Errorf("invalid or duplicate district code")
		}
		seen[row[0]] = true
		projected, other, _, err := districtWKT(row[2], false)
		if err != nil {
			return nil, nil, err
		}
		kind, polys, box, err := districtWKT(row[3], true)
		if err != nil {
			return nil, nil, err
		}
		if projected != kind || len(other) != len(polys) {
			return nil, nil, fmt.Errorf("inconsistent district geometry")
		}
		for j, poly := range polys {
			if len(poly) != len(other[j]) {
				return nil, nil, fmt.Errorf("inconsistent district ring count")
			}
			for k, ring := range poly {
				if len(ring) != len(other[j][k]) {
					return nil, nil, fmt.Errorf("inconsistent district vertex count")
				}
			}
		}
		var coords any = polys
		if kind == "Polygon" {
			coords = polys[0]
		}
		geometry, err := json.Marshal(struct {
			Type        string `json:"type"`
			Coordinates any    `json:"coordinates"`
		}{kind, coords})
		if err != nil {
			return nil, nil, err
		}
		bbox, err := json.Marshal(box)
		if err != nil {
			return nil, nil, err
		}
		rows[i] = append(row, string(geometry), string(bbox))
	}
	return append(columns, "geometry", "bbox"), rows, nil
}

// Support only explicit all-day VEVENT records. DTEND is exclusive.
// Preserve basic iCalendar date strings and unfold continuation lines.
func holidayRows(data []byte) ([]string, [][]string, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if strings.ContainsRune(text, '\r') || strings.Count(text, "\n") > 50000 {
		return nil, nil, fmt.Errorf("invalid calendar line ending or excessive line count")
	}
	text = strings.NewReplacer("\n ", "", "\n\t", "").Replace(text)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) < 3 || lines[0] != "BEGIN:VCALENDAR" || lines[len(lines)-1] != "END:VCALENDAR" {
		return nil, nil, fmt.Errorf("incomplete holiday calendar")
	}
	header := map[string]string{}
	var event map[string]string
	uids := map[string]bool{}
	var rows [][]string
	columns := []string{"DTSTART", "DTEND", "SUMMARY", "DESCRIPTION", "UID", "DTSTAMP"}
	unescape := strings.NewReplacer(`\\`, `\`, `\,`, ",", `\;`, ";", `\n`, "\n", `\N`, "\n")
	for _, line := range lines[1 : len(lines)-1] {
		if event == nil && line == "BEGIN:VEVENT" {
			if len(rows) >= 4096 {
				return nil, nil, fmt.Errorf("too many holiday records")
			}
			event = map[string]string{}
			continue
		}
		if event != nil && line == "END:VEVENT" {
			start, e1 := time.Parse("20060102", event["DTSTART"])
			end, e2 := time.Parse("20060102", event["DTEND"])
			stamp, e3 := time.Parse("20060102T150405Z", event["DTSTAMP"])
			validDates := e1 == nil && e2 == nil && end.After(start)
			validStamp := e3 == nil && stamp.Format("20060102T150405Z") == event["DTSTAMP"]
			if len(event) != len(columns) || !validDates || !validStamp || uids[event["UID"]] {
				return nil, nil, fmt.Errorf("incomplete or invalid all-day holiday")
			}
			uids[event["UID"]] = true
			row := make([]string, len(columns))
			for i, col := range columns {
				row[i] = event[col]
			}
			rows = append(rows, row)
			event = nil
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(value) == "" {
			return nil, nil, fmt.Errorf("invalid calendar property")
		}
		target := event
		if event == nil {
			if len(rows) != 0 || !slices.Contains([]string{"VERSION", "PRODID", "X-WR-CALNAME", "NAME", "CALSCALE"}, key) {
				return nil, nil, fmt.Errorf("unexpected calendar property")
			}
			target = header
		} else {
			switch key {
			case "DTSTART;VALUE=DATE", "DTEND;VALUE=DATE":
				key = strings.TrimSuffix(key, ";VALUE=DATE")
			case "SUMMARY", "DESCRIPTION", "UID":
				value = unescape.Replace(value)
			case "DTSTAMP":
			default:
				return nil, nil, fmt.Errorf("unsupported holiday property")
			}
		}
		if _, ok := target[key]; ok {
			return nil, nil, fmt.Errorf("duplicate calendar property")
		}
		target[key] = value
	}
	if event != nil || len(rows) == 0 || header["VERSION"] != "2.0" || header["PRODID"] == "" || (header["CALSCALE"] != "" && header["CALSCALE"] != "GREGORIAN") {
		return nil, nil, fmt.Errorf("invalid holiday calendar")
	}
	return columns, rows, nil
}
