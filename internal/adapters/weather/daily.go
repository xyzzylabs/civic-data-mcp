package weather

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	DailyVersion   = "bcn-meteocat-daily/v1"
	DailySuffix    = "_MeteoCat_Detall_Estacions.csv"
	dailyHeader    = "DATA_LECTURA,DATA_EXTREM,CODI_ESTACIO,ACRÒNIM,VALOR"
	dailyCatalogue = "https://datos.gob.es/es/catalogo/l01080193-medidas-de-las-estaciones-meteorologicas-de-la-ciudad-de-barcelona1"
)

var DailyAdapter = snapshot.Adapter{Zone: "Europe/Madrid", Describe: describeDaily, Read: readDaily}
var dailyResource = regexp.MustCompile(`^/data/dataset/` + catalog.DailyID + `/resource/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/download$`)
var decimal = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// Day contains raw publisher values. The date label carries no assertion
// about UTC boundaries, measurement units, status or a subdaily interval.
type Day struct {
	Date string   `json:"date"`
	TM   *float64 `json:"tm"`
	PPT  *float64 `json:"ppt"`
}

type DailyIndex struct {
	Stations map[string]map[string]Day `json:"stations"`
}

func (idx *DailyIndex) Day(station, date string) Day {
	if d, ok := idx.Stations[station][date]; ok {
		return d
	}
	return Day{Date: date}
}

func describeDaily(p snapshot.Pin, start time.Time) (snapshot.Manifest, error) {
	var m snapshot.Manifest
	if p.File != start.Format("2006")+DailySuffix {
		return m, fail("unsupported_edition", "expected the municipal MeteoCat CSV for this year")
	}
	m = snapshot.Manifest{
		Publisher: "Ajuntament de Barcelona", DatasetID: catalog.DailyID,
		Member: p.File, Encoding: "UTF-8", Columns: dailyHeader, Excluded: &snapshot.Excluded{},
		FinalURL: "unknown", Rights: "Redistribution terms unverified. Local analysis only.",
		Measurement: "Raw TM and PPT by DATA_LECTURA date label. Units, flags and interval boundaries unverified.",
		Parser:      "bcn-meteocat-csv/v1", Transform: DailyVersion,
		IndexSchema: "TM and PPT by station and date label in the selected month. No observation timestamps.",
	}
	if p.Synthetic {
		m.Publisher, m.DatasetID, m.DistributionID = "Synthetic fixture", "synthetic-daily", "synthetic"
		m.FinalURL, m.Rights = "not applicable", "Generated test inputs only."
		p.URL, p.Catalogue = "", ""
	} else {
		u, err := url.Parse(p.URL)
		if err != nil || u.Scheme != "https" || u.Host != "opendata-ajuntament.barcelona.cat" || !dailyResource.MatchString(u.Path) {
			return m, fail("unsupported_edition", "expected a municipal MeteoCat distribution")
		}
		m.DistributionID = dailyResource.FindStringSubmatch(u.Path)[1]
		p.URL = "https://" + u.Host + u.Path
		if p.Catalogue != "" && p.Catalogue != dailyCatalogue {
			return m, fail("invalid_manifest", "unexpected MeteoCat catalogue reference")
		}
	}
	m.Input = p
	return m, nil
}

func readDaily(f *os.File, m *snapshot.Manifest, start, end time.Time) (any, error) {
	const maxBytes = 4 << 20
	if m.Bytes > maxBytes {
		return nil, fail("budget_exceeded", "MeteoCat CSV exceeds 4 MiB")
	}
	raw, err := io.ReadAll(io.NewSectionReader(f, 0, m.Bytes))
	if err != nil || int64(len(raw)) != m.Bytes {
		return nil, fail("storage_error", "cannot read MeteoCat CSV")
	}
	m.CSVBytes = m.Bytes
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, fail("unsupported_format", "expected UTF-8 MeteoCat CSV")
	}
	// Keep field counts bounded even on a malformed page of delimiters.
	for line := range bytes.Lines(raw) {
		if len(line) > 1024 {
			return nil, fail("budget_exceeded", "MeteoCat line too long")
		}
	}
	dec := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
	dec.FieldsPerRecord = 5
	header, err := dec.Read()
	if err != nil || strings.Join(header, ",") != dailyHeader {
		return nil, fail("schema_changed", "unexpected MeteoCat header")
	}
	idx := &DailyIndex{Stations: map[string]map[string]Day{}}
	seen := map[[3]string]bool{}
	first, after := start.Format(time.DateOnly), end.Format(time.DateOnly)
	for {
		row, err := dec.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fail("schema_changed", "invalid MeteoCat CSV record")
		}
		m.Clock.Total++
		if m.Clock.Total > 50000 {
			return nil, fail("budget_exceeded", "too many MeteoCat observations")
		}
		date, station, variable := row[0], row[2], row[3]
		label, err := time.Parse(time.DateOnly, date)
		if err != nil || label.Year() != start.Year() {
			return nil, fail("schema_changed", "invalid date label for this MeteoCat year")
		}
		if date < first || date >= after {
			m.Excluded.OutsideMonth++
			continue
		}
		if variable != "TM" && variable != "PPT" {
			m.Excluded.OtherVariables++
			continue
		}
		if !ValidStation(station) || (row[1] != "" && row[1] != "NA") {
			return nil, fail("schema_changed", "unexpected MeteoCat station or extreme timestamp")
		}
		key := [3]string{date, station, variable}
		if seen[key] {
			return nil, fail("ambiguous_edition", "duplicate MeteoCat station, date and variable")
		}
		seen[key] = true
		if idx.Stations[station] == nil {
			idx.Stations[station] = map[string]Day{}
		}
		d := idx.Day(station, date)
		if row[4] == "" || row[4] == "NA" {
			m.Counts.MissingValue++
		} else {
			v, err := strconv.ParseFloat(row[4], 64)
			if err != nil || !decimal.MatchString(row[4]) {
				return nil, fail("schema_changed", "invalid MeteoCat decimal value")
			}
			if variable == "TM" {
				d.TM = &v
			} else {
				d.PPT = &v
			}
			m.Counts.Rows++
		}
		idx.Stations[station][date] = d
	}
	if len(seen) == 0 {
		return nil, fail("outside_coverage", "no TM or PPT rows for this month")
	}
	return idx, nil
}

func DecodeDaily(m snapshot.Manifest, b []byte) (*DailyIndex, error) {
	if m.Transform != DailyVersion || m.Timezone != DailyAdapter.Zone {
		return nil, fail("unsupported_edition", "expected a municipal date-only weather snapshot")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return nil, err
	}
	first, after := start.Format(time.DateOnly), end.Format(time.DateOnly)
	var idx DailyIndex
	bad := fail("schema_changed", "invalid municipal weather index")
	if json.Unmarshal(b, &idx) != nil || len(idx.Stations) == 0 || m.Excluded == nil {
		return nil, bad
	}
	for station, days := range idx.Stations {
		if !ValidStation(station) || len(days) == 0 {
			return nil, bad
		}
		for date, d := range days {
			if _, err := time.Parse(time.DateOnly, date); err != nil || date != d.Date || date < first || date >= after {
				return nil, bad
			}
		}
	}
	return &idx, nil
}
