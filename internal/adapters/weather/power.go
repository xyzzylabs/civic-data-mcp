package weather

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	PowerVersion   = "power-hourly/v1"
	PowerPublisher = "NASA POWER"
	PowerCatalogue = "https://power.larc.nasa.gov/docs/services/api/temporal/hourly/"
	powerEndpoint  = "https://power.larc.nasa.gov/api/temporal/hourly/point"
	powerParser    = "power-merra2-csv/v1"
	powerFields    = "YEAR,MO,DY,HR,T2M,PRECTOTCORR"
	powerZone      = "Europe/Madrid"
)

// POWER accepts whole UTC dates, inclusive. Request the dates that contain
// the local month's first and last elapsed hours, then clip after parsing.
func powerURL(p snapshot.PowerPoint, start time.Time) string {
	return powerEndpoint + "?" + url.Values{
		"community": {"RE"}, "format": {"CSV"}, "time-standard": {"UTC"},
		"parameters": {"T2M,PRECTOTCORR"},
		"latitude":   {fmt.Sprintf("%.5f", p.Lat)}, "longitude": {fmt.Sprintf("%.5f", p.Lon)},
		"start": {start.UTC().Format("20060102")}, "end": {start.AddDate(0, 1, 0).Add(-time.Hour).UTC().Format("20060102")},
	}.Encode()
}

func powerPoint(p snapshot.PowerPoint) bool {
	return p.Lat >= 40 && p.Lat <= 43.5 && p.Lon > 0 && p.Lon <= 4 &&
		math.Round(p.Lat*1e5)/1e5 == p.Lat && math.Round(p.Lon*1e5)/1e5 == p.Lon
}

// Only the canonical public export is eligible for operator acquisition.
func ValidPowerURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	q := u.Query()
	a, e1 := strconv.ParseFloat(q.Get("latitude"), 64)
	b, e2 := strconv.ParseFloat(q.Get("longitude"), 64)
	d, e3 := time.Parse("20060102", q.Get("start"))
	p := snapshot.PowerPoint{Lat: a, Lon: b}
	start, _, e4 := snapshot.Month(d.AddDate(0, 0, 1).Format("2006-01"), powerZone)
	return e1 == nil && e2 == nil && e3 == nil && e4 == nil && start.Year() >= 2001 && powerPoint(p) && raw == powerURL(p, start)
}

func validPowerProfile(id string, profile *snapshot.Profile) bool {
	return profile != nil && profile.Power != nil && powerPoint(*profile.Power) &&
		profile.City != "" && strings.TrimSpace(profile.Title) != "" && id == "pack:"+profile.City+":power" &&
		len(profile.Columns) == 0 && len(profile.Stations) == 0 && len(profile.KeyColumns) == 0 && len(profile.RequiredValues) == 0 &&
		profile.Date == "" && profile.Label == "" && profile.Latitude == "" && profile.Longitude == "" && profile.Edition == "" && profile.Delimiter == ""
}

func PowerAdapter(id string, profile *snapshot.Profile) snapshot.Adapter {
	return snapshot.Adapter{Zone: powerZone, Read: readPower, Describe: func(pin snapshot.Pin, start time.Time) (snapshot.Manifest, error) {
		if !validPowerProfile(id, profile) || pin.Synthetic || !ValidPowerURL(pin.URL) || pin.URL != powerURL(*profile.Power, start) ||
			pin.Catalogue != PowerCatalogue || pin.File != profile.City+"-power-"+start.Format("2006-01")+".csv" {
			return snapshot.Manifest{}, fail("invalid_manifest", "expected a NASA POWER hourly UTC CSV for the selected municipal point and month")
		}
		return snapshot.Manifest{
			Profile: profile, Input: pin, DatasetID: id, Publisher: PowerPublisher, DistributionID: pin.File, Member: pin.File, FinalURL: "unknown",
			Transform: PowerVersion, Parser: powerParser, Encoding: "UTF-8", Columns: powerFields, Timezone: powerZone,
			Excluded:    &snapshot.Excluded{},
			Measurement: "NASA POWER MERRA-2 gridded reanalysis at a municipal query point. Regional values may be identical across cities. T2M at 2 m (°C), PRECTOTCORR corrected precipitation (mm/hour). Interpret HR as the start of the UTC hour. No station quality flags.",
			IndexSchema: "Elapsed local hours. Separate availability and integer hundredths for temperature and precipitation. Missing source values and absent rows remain distinct.",
			Rights:      "Credit NASA POWER Project and NASA GMAO MERRA-2. See https://power.larc.nasa.gov/docs/acknowledgements/ for attribution.",
		}, nil
	}}
}

// IsPower checks the provider mapping independently of a pack installation.
// This also supports a verified revision or a restored evidence bundle.
func IsPower(m snapshot.Manifest) bool {
	if m.Transform != PowerVersion || m.Parser != powerParser || m.Timezone != powerZone || m.Publisher != PowerPublisher ||
		m.Columns != powerFields || !validPowerProfile(m.DatasetID, m.Profile) {
		return false
	}
	start, _, err := snapshot.Month(m.DeclaredMonth, powerZone)
	if err != nil {
		return false
	}
	_, err = PowerAdapter(m.DatasetID, m.Profile).Describe(m.Input, start)
	return err == nil
}

type powerValue struct {
	State      int   `json:"state"`
	Hundredths int32 `json:"hundredths,omitempty"`
}
type powerHour struct {
	Temp powerValue `json:"t2m"`
	Rain powerValue `json:"prectotcorr"`
}
type PowerIndex struct {
	Hours []powerHour `json:"hours"`
	start time.Time
}

// Fail on a changed precision instead of silently rounding a new product.
func powerNumber(raw string, rain bool) (powerValue, error) {
	if raw == "" || raw == "-999" || raw == "-999.0" || raw == "-999.00" {
		return powerValue{State: missingValue}, nil
	}
	whole, frac, _ := strings.Cut(raw, ".")
	if !decimal.MatchString(raw) || len(frac) > 2 {
		return powerValue{}, fail("schema_changed", "invalid NASA POWER number or precision")
	}
	n, err := strconv.ParseInt(whole+frac+strings.Repeat("0", 2-len(frac)), 10, 32)
	if err != nil || rain && n < 0 {
		return powerValue{}, fail("schema_changed", "invalid POWER value or negative precipitation")
	}
	return powerValue{State: valid, Hundredths: int32(n)}, nil
}

func powerHeader(lines *bufio.Scanner, p snapshot.PowerPoint, start, end time.Time) bool {
	take := func() string {
		if !lines.Scan() {
			return ""
		}
		return strings.Join(strings.Fields(lines.Text()), " ")
	}
	if take() != "-BEGIN HEADER-" || take() != "NASA/POWER Source Native Resolution Hourly Data" ||
		take() != fmt.Sprintf("Dates (month/day/year): %s through %s in UTC", start.UTC().Format("01/02/2006"), end.Add(-time.Hour).UTC().Format("01/02/2006")) {
		return false
	}
	coords := strings.Fields(take())
	if len(coords) != 5 || coords[0] != "Location:" || coords[1] != "Latitude" || coords[3] != "Longitude" {
		return false
	}
	match := func(s string, want float64) bool {
		x, err := strconv.ParseFloat(s, 64)
		// The header rounds the five-decimal query to four decimal places.
		return err == nil && math.Abs(x-want) <= 0.000050001
	}
	return match(coords[2], p.Lat) && match(coords[4], p.Lon) &&
		strings.HasPrefix(take(), "Elevation from MERRA-2: Average for 0.5 x 0.625 degree lat/lon region = ") &&
		take() == "The value for missing source data that cannot be computed or is outside of the sources availability range: -999" &&
		take() == "Parameter(s):" && take() == "T2M MERRA-2 Temperature at 2 Meters (C)" &&
		take() == "PRECTOTCORR MERRA-2 Precipitation Corrected (mm/hour)" &&
		take() == "-END HEADER-" && take() == powerFields
}

func readPower(f *os.File, m *snapshot.Manifest, start, end time.Time) (any, error) {
	if m.Bytes > 1<<20 {
		return nil, fail("budget_exceeded", "POWER point CSV exceeds 1 MiB")
	}
	m.CSVBytes = m.Bytes
	lines := bufio.NewScanner(io.NewSectionReader(f, 0, m.Bytes))
	lines.Buffer(make([]byte, 4096), 4096)
	if !powerHeader(lines, *m.Profile.Power, start, end) {
		return nil, fail("schema_changed", "unexpected POWER product, units, clock, coordinates or date range")
	}
	idx := PowerIndex{Hours: make([]powerHour, int(end.Sub(start)/time.Hour))}
	firstDay, lastDay := start.UTC().Truncate(24*time.Hour), end.Add(-time.Hour).UTC().Truncate(24*time.Hour)
	var last time.Time
	for lines.Scan() {
		fields := strings.Split(lines.Text(), ",")
		if len(fields) != 6 {
			return nil, fail("schema_changed", "expected six POWER CSV columns")
		}
		var key [4]int
		for j := range key {
			n, err := strconv.Atoi(fields[j])
			if err != nil || n < 0 || n > 9999 {
				return nil, fail("schema_changed", "invalid POWER UTC key")
			}
			key[j] = n
		}
		y, mo, d, h := key[0], time.Month(key[1]), key[2], key[3]
		t := time.Date(y, mo, d, h, 0, 0, 0, time.UTC)
		if t.Year() != y || t.Month() != mo || t.Day() != d || t.Hour() != h || t.Before(firstDay) || !t.Before(lastDay.Add(24*time.Hour)) || !last.Before(t) {
			return nil, fail("schema_changed", "expected increasing unique POWER UTC hours inside the requested dates")
		}
		last = t
		temp, err := powerNumber(fields[4], false)
		if err != nil {
			return nil, err
		}
		rain, err := powerNumber(fields[5], true)
		if err != nil {
			return nil, err
		}
		m.Clock.Total++
		if t.Before(start) || !t.Before(end) {
			m.Excluded.OutsideMonth++
			continue
		}
		if m.Counts.Rows == 0 {
			m.ObservedFirstUTC = t.Format(time.RFC3339)
		}
		m.ObservedLastUTC = t.Format(time.RFC3339)
		m.Counts.Rows++
		idx.Hours[int(t.Sub(start)/time.Hour)] = powerHour{temp, rain}
	}
	if lines.Err() != nil || m.Counts.Rows == 0 {
		return nil, fail("schema_changed", "unreadable POWER CSV or no hours in requested month")
	}
	return idx, nil
}

func DecodePower(m snapshot.Manifest, b []byte) (*PowerIndex, error) {
	if !IsPower(m) {
		return nil, fail("unsupported_edition", "expected a NASA POWER hourly point snapshot")
	}
	start, end, _ := snapshot.Month(m.DeclaredMonth, powerZone)
	var idx PowerIndex
	bad := fail("schema_changed", "invalid NASA POWER hourly index")
	if json.Unmarshal(b, &idx) != nil || len(idx.Hours) != int(end.Sub(start)/time.Hour) {
		return nil, bad
	}
	rows := 0
	for _, h := range idx.Hours {
		if (h.Temp.State == absent) != (h.Rain.State == absent) || h.Rain.Hundredths < 0 {
			return nil, bad
		}
		if h.Temp.State != absent {
			rows++
		}
		for _, v := range []powerValue{h.Temp, h.Rain} {
			if v.State != valid && ((v.State != missingValue && v.State != absent) || v.Hundredths != 0) {
				return nil, bad
			}
		}
	}
	if rows == 0 || rows != m.Counts.Rows {
		return nil, bad
	}
	idx.start = start
	return &idx, nil
}

func (v powerValue) measure() (*float64, Coverage) {
	switch v.State {
	case valid:
		value := float64(v.Hundredths) / 100
		return &value, Coverage{UsableUnflagged: 1}
	case missingValue:
		return nil, Coverage{MissingValue: 1}
	default:
		return nil, Coverage{Absent: 1}
	}
}
func (p *PowerIndex) At(t time.Time) Hour {
	var row powerHour
	if i := int(t.Sub(p.start) / time.Hour); !t.Before(p.start) && i < len(p.Hours) {
		row = p.Hours[i]
	}
	var h Hour
	h.TemperatureC, h.TemperatureCoverage = row.Temp.measure()
	h.PrecipitationMM, h.PrecipitationCoverage = row.Rain.measure()
	return h
}

// SeriesDigest compares identical value sequences independently of city names,
// coordinate headers and capture revisions. Evidence IDs still bind every byte.
func (p *PowerIndex) SeriesDigest(first, last int) string {
	var out strings.Builder
	field := func(v powerValue) string {
		if v.State != valid {
			return ""
		}
		return strconv.Itoa(int(v.Hundredths))
	}
	for i := first; i < last; i++ {
		h := p.Hours[i]
		fmt.Fprintf(&out, "%s,%s,%s\n", p.start.Add(time.Duration(i)*time.Hour).UTC().Format(time.RFC3339), field(h.Temp), field(h.Rain))
	}
	return snapshot.Hash([]byte(out.String()))
}
