package weather

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func powerFixture(t *testing.T, month string) (snapshot.Manifest, time.Time, time.Time, string) {
	t.Helper()
	start, end, err := snapshot.Month(month, powerZone)
	if err != nil {
		t.Fatal(err)
	}
	p := &snapshot.Profile{City: "example", Title: "Test point", Power: &snapshot.PowerPoint{Lat: 41.61481, Lon: 0.62665}}
	pin := snapshot.Pin{File: "example-power-" + month + ".csv", URL: powerURL(*p.Power, start), Catalogue: PowerCatalogue}
	m, err := PowerAdapter("pack:example:power", p).Describe(pin, start)
	if err != nil {
		t.Fatal(err)
	}
	m.DeclaredMonth = month
	header := fmt.Sprintf(`-BEGIN HEADER-
NASA/POWER Source Native Resolution Hourly Data
Dates (month/day/year): %s through %s in UTC
Location: Latitude  41.6148   Longitude 0.6267
Elevation from MERRA-2: Average for 0.5 x 0.625 degree lat/lon region = 100.00 meters
The value for missing source data that cannot be computed or is outside of the sources availability range: -999
Parameter(s):
T2M             MERRA-2 Temperature at 2 Meters (C)
PRECTOTCORR     MERRA-2 Precipitation Corrected (mm/hour)
-END HEADER-
YEAR,MO,DY,HR,T2M,PRECTOTCORR
`, start.UTC().Format("01/02/2006"), end.Add(-time.Hour).UTC().Format("01/02/2006"))
	return m, start, end, header
}

func parsePowerFixture(t *testing.T, m *snapshot.Manifest, a, b time.Time, raw string) (*PowerIndex, error) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "point-*.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString(raw); err != nil {
		t.Fatal(err)
	}
	m.Bytes = int64(len(raw))
	v, err := readPower(f, m, a, b)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return DecodePower(*m, encoded)
}

func TestPowerClipMissingAndNumericZero(t *testing.T) {
	m, a, b, head := powerFixture(t, "2025-04")
	raw := head + `2025,3,31,21,80,40
2025,3,31,22,-0.01,0.0
2025,3,31,23,-999.0,0.01
2025,4,1,1,12,-999
2025,4,1,2,,0
2025,4,30,21,19.04,3.01
2025,4,30,22,82,42
`
	idx, err := parsePowerFixture(t, &m, a, b, raw)
	if err != nil {
		t.Fatal(err)
	}
	if m.Clock.Total != 7 || m.Counts.Rows != 5 || m.Excluded.OutsideMonth != 2 || len(idx.Hours) != 720 || m.ObservedFirstUTC != "2025-03-31T22:00:00Z" || m.ObservedLastUTC != "2025-04-30T21:00:00Z" {
		t.Fatal(m)
	}
	at := func(offset int) Hour { return idx.At(a.Add(time.Duration(offset) * time.Hour)) }
	if *at(0).TemperatureC != -0.01 || *at(0).PrecipitationMM != 0 || at(0).PrecipitationCoverage.UsableUnflagged != 1 || at(0).TemperatureCoverage.Valid != 0 || *at(719).PrecipitationMM != 3.01 {
		t.Fatal(at(0), at(719))
	}
	if at(1).TemperatureC != nil || at(1).TemperatureCoverage.MissingValue != 1 || *at(1).PrecipitationMM != 0.01 || at(3).PrecipitationMM != nil || at(3).PrecipitationCoverage.MissingValue != 1 || at(4).TemperatureCoverage.MissingValue != 1 {
		t.Fatal("missing values conflated with zero")
	}
	for _, i := range []int{-1, 2, 720} {
		if at(i).PrecipitationMM != nil || at(i).TemperatureCoverage.Absent != 1 {
			t.Fatal(i)
		}
	}
	if idx.SeriesDigest(0, 2) != snapshot.Hash([]byte("2025-03-31T22:00:00Z,-1,0\n2025-03-31T23:00:00Z,,1\n")) {
		t.Fatal("incorrect canonical series digest")
	}
	idx.Hours[2].Rain = powerValue{State: valid}
	encoded, _ := json.Marshal(idx)
	if _, err := DecodePower(m, encoded); err == nil {
		t.Fatal("accepted inconsistent missing row")
	}
}

func TestPowerDST(t *testing.T) {
	for _, tc := range []struct {
		month, rows string
		n           int
		utc         string
	}{
		{"2025-03", "2025,3,30,0,10,0\n2025,3,30,1,11,0\n", 743, "2025-03-30T00:00:00Z"},
		{"2025-10", "2025,10,26,0,10,0\n2025,10,26,1,11,0\n", 745, "2025-10-26T00:00:00Z"},
	} {
		m, a, b, head := powerFixture(t, tc.month)
		idx, err := parsePowerFixture(t, &m, a, b, head+tc.rows)
		if err != nil {
			t.Fatal(err)
		}
		x, _ := time.Parse(time.RFC3339, tc.utc)
		if len(idx.Hours) != tc.n || *idx.At(x.In(a.Location())).TemperatureC != 10 || *idx.At(x.Add(time.Hour).In(a.Location())).TemperatureC != 11 {
			t.Fatal(tc.month)
		}
	}
}

func TestPowerRejectChangedExport(t *testing.T) {
	m, a, b, head := powerFixture(t, "2025-04")
	row := "2025,4,1,1,12.00,0.10\n"
	good := head + row
	for _, bad := range []string{
		head, head + row + row, head + row + "2025,4,1,0,12,0\n", head + "2025,4,31,0,10,0\n", head + "2025,4,1,24,10,0\n", head + "2025,3,30,22,10,0\n",
		strings.Replace(good, "in UTC", "in LST", 1), strings.Replace(good, "mm/hour", "mm/day", 1),
		strings.Replace(good, "41.6148", "41.6000", 1), strings.Replace(good, "-999", "-1", 1), strings.Replace(good, "PRECTOTCORR", "PRECTOT", 1),
		head + "2025,4,1,0,10,-0.01\n", head + "2025,4,1,0,NaN,0\n", head + "2025,4,1,0,10,0.001\n",
	} {
		c := m
		c.Excluded = &snapshot.Excluded{}
		if _, err := parsePowerFixture(t, &c, a, b, bad); err == nil {
			t.Errorf("accepted changed data %q", bad)
		}
	}
	for _, raw := range []string{
		m.Input.URL + "&latitude=42", m.Input.URL + "&api_key=ignored", strings.Replace(m.Input.URL, "UTC", "LST", 1),
		strings.Replace(m.Input.URL, "power.larc.nasa.gov", "example.org", 1), strings.Replace(m.Input.URL, "20250331", "20250401", 1),
	} {
		if ValidPowerURL(raw) {
			t.Fatal("accepted altered URL")
		}
	}
	shifted := *m.Profile.Power
	shifted.Lat = 42.0
	m.Input.URL = powerURL(shifted, a)
	if !ValidPowerURL(m.Input.URL) || IsPower(m) {
		t.Fatal("wrong municipal query point accepted")
	}
}
