// Package bicing reads the municipal station status and information streams.
package bicing

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/seven"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	StatusVersion     = "bicing-status/v1"
	LocationVersion   = "bicing-locations/v1"
	statusColumns     = "station_id,num_bikes_available,num_bikes_available_types.mechanical,num_bikes_available_types.ebike,num_docks_available,last_reported,is_charging_station,status,is_installed,is_renting,is_returning,traffic,last_updated,ttl,V1"
	infoColumns       = "station_id,name,physical_configuration,lat,lon,altitude,address,cross_street,post_code,capacity,is_charging_station,short_name,nearby_distance,x_ride_code_support,rental_uris,is_valet_station,last_updated,ttl,V1"
	legacyInfoColumns = "station_id,name,physical_configuration,lat,lon,altitude,address,post_code,capacity,is_charging_station,nearby_distance,x_ride_code_support,rental_uris,cross_street,last_updated,ttl,is_valet_station,x_valet_station_details,V1,short_name"
	extendedParser    = "bcn-bicing-7z/v2"
	maxRows           = 8_000_000
	maxStations       = 2048
	maxPerStation     = 50000
)

var Profile = snapshot.Adapter{Zone: "Europe/Madrid", Describe: describe, Read: read}
var filename = regexp.MustCompile(`^[0-9]{4}_[0-9]{2}_[A-Za-z]+_BicingNou_(ESTACIONS|INFORMACIO)\.7z$`)
var resource = regexp.MustCompile(`^/data/dataset/([a-f0-9-]+)/resource/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/download$`)
var catalogue = regexp.MustCompile(`^/[a-z]{2}/catalogo/[a-z0-9-]+$`)

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }

func describe(p snapshot.Pin, start time.Time) (snapshot.Manifest, error) {
	var m snapshot.Manifest
	match := filename.FindStringSubmatch(p.File)
	if match == nil || !strings.HasPrefix(p.File, start.Format("2006_01_")) {
		return m, fail("unsupported_edition", "expected a Bicing archive for the requested month")
	}
	m = snapshot.Manifest{Publisher: "Ajuntament de Barcelona", Member: strings.TrimSuffix(p.File, ".7z") + ".csv", Encoding: "UTF-8", FinalURL: "unknown", Rights: "Redistribution terms unverified. Local analysis only.", Parser: "bcn-bicing-7z/v1", Excluded: &snapshot.Excluded{}}
	if match[1] == "ESTACIONS" {
		m.DatasetID = catalog.BicingStatusID
		m.Columns = statusColumns
		m.Measurement = "Bikes and docks available at station updates. Unix seconds."
		m.Transform = StatusVersion
		m.IndexSchema = "Hourly keyed and fresh IDs, inventory diagnostics and timestamped station reports"
	} else {
		m.DatasetID = catalog.BicingInfoID
		m.Columns = infoColumns
		m.Measurement = "Observed station coordinates in decimal degrees (latitude, longitude). Unix seconds."
		m.Transform = LocationVersion
		m.IndexSchema = "Time-ordered station position runs over observed update ticks"
	}
	if p.Synthetic {
		m.Publisher = "Synthetic fixture"
		m.DatasetID = "synthetic-" + match[1]
		m.DistributionID = "synthetic"
		m.FinalURL = "not applicable"
		m.Rights = "Generated test inputs only."
		p.URL, p.Catalogue = "", ""
	} else {
		u, err := url.Parse(p.URL)
		if err != nil || u.Scheme != "https" || u.Host != "opendata-ajuntament.barcelona.cat" {
			return m, fail("unsupported_edition", "expected a municipal Bicing distribution")
		}
		r := resource.FindStringSubmatch(u.Path)
		if r == nil || r[1] != m.DatasetID {
			return m, fail("unsupported_edition", "Bicing file and publisher dataset disagree")
		}
		m.DistributionID = r[2]
		p.URL = "https://" + u.Host + u.Path
		if p.Catalogue != "" {
			c, err := url.Parse(p.Catalogue)
			if err != nil || len(c.Path) > 1024 || c.Scheme != "https" || c.Host != "datos.gob.es" || !catalogue.MatchString(c.Path) {
				return m, fail("invalid_manifest", "unexpected catalogue reference")
			}
			p.Catalogue = "https://" + c.Host + c.Path
		}
	}
	m.Input = p
	return m, nil
}

func read(f *os.File, m *snapshot.Manifest, start, end time.Time) (any, error) {
	var data any
	n, err := seven.Read(f, m.Member, func(r io.Reader) error {
		var err error
		data, err = scan(r, m, start, end)
		return err
	})
	m.CSVBytes = n
	return data, err
}

func missing(s string) bool { return s == "" || s == "NA" }

func scan(r io.Reader, m *snapshot.Manifest, start, end time.Time) (any, error) {
	// Both feeds use quoted, single-line CSV. Cap lines before CSV decoding.
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 16<<10), 16<<10)
	var rowSource bytes.Reader
	dec := csv.NewReader(&rowSource)
	dec.ReuseRecord = true
	// csv.Reader fixes record width from the first line. Only the exact
	// supported header layouts can select that width and update column.
	var first, last int64
	status := m.Transform == StatusVersion
	var quality []Quality
	if status {
		quality = make([]Quality, int(end.Sub(start)/time.Hour))
	}
	var updated int
	reports := map[string][]Observation{}
	positions := map[string][]point{}
	names := map[string]string{}
	for line := 1; lines.Scan(); line++ {
		raw := lines.Bytes()
		if line == 1 {
			raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
		}
		if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
			return nil, fail("schema_changed", "invalid UTF-8 CSV")
		}
		rowSource.Reset(raw)
		row, err := dec.Read()
		if err != nil {
			return nil, fail("schema_changed", fmt.Sprintf("invalid CSV at line %d", line))
		}
		if line == 1 {
			if m.Transform == LocationVersion && slices.Equal(row, strings.Split(legacyInfoColumns, ",")) {
				m.Columns = legacyInfoColumns
				m.Parser = extendedParser
			}
			if !slices.Equal(row, strings.Split(m.Columns, ",")) {
				return nil, fail("schema_changed", "unexpected Bicing header")
			}
			updated = slices.Index(row, "last_updated")
			continue
		}
		m.Clock.Total++
		if m.Clock.Total > maxRows {
			return nil, fail("budget_exceeded", "too many Bicing rows")
		}
		if missing(row[0]) || missing(row[updated]) {
			m.Excluded.Unkeyed++
			continue
		}
		id, err := strconv.ParseUint(row[0], 10, 32)
		if err != nil || strconv.FormatUint(id, 10) != row[0] {
			return nil, fail("schema_changed", "invalid station_id")
		}
		ts, err := strconv.ParseInt(row[updated], 10, 64)
		if err != nil || ts < 0 || ts > 4_102_444_800 {
			return nil, fail("schema_changed", "invalid last_updated seconds")
		}
		if ts < start.Unix() || ts >= end.Unix() {
			m.Excluded.OutsideMonth++
			continue
		}
		if first == 0 || ts < first {
			first = ts
		}
		if ts > last {
			last = ts
		}
		key, ok := names[row[0]]
		if !ok {
			if len(names) >= maxStations {
				return nil, fail("budget_exceeded", "too many stations")
			}
			key = strings.Clone(row[0])
			names[key] = key
		}
		if len(reports[key])+len(positions[key]) >= maxPerStation {
			return nil, fail("budget_exceeded", "too many observations for one station")
		}
		if status {
			q := &quality[(ts-start.Unix())/3600]
			v, err := observation(row, ts, q)
			if err != nil {
				return nil, err
			}
			if v.State == notInService || v.State == planned || q.NegativeBikeType > 0 {
				m.Parser = extendedParser
			}
			reports[key] = append(reports[key], v)
		} else {
			p := coordinate(row, ts)
			if !p.valid() {
				m.Excluded.InvalidCoordinates++
			}
			positions[key] = append(positions[key], p)
		}
	}
	if lines.Err() != nil {
		return nil, fail("unsupported_format", "Bicing read or line limit failure")
	}
	if first == 0 {
		return nil, fail("outside_coverage", "no keyed timestamps in declared month")
	}
	m.ObservedFirstUTC = time.Unix(first, 0).UTC().Format(time.RFC3339)
	m.ObservedLastUTC = time.Unix(last, 0).UTC().Format(time.RFC3339)
	if status {
		return statusIndex(reports, m, start, quality)
	}
	return locationIndex(positions, m)
}

// AcceptsParser reports the two schemas selected while reading Bicing rows.
// The archive basename does not identify which CSV header is inside it.
func AcceptsParser(m snapshot.Manifest) bool {
	return (m.Transform == LocationVersion || m.Transform == StatusVersion) && (m.Parser == "bcn-bicing-7z/v1" || m.Parser == extendedParser)
}
