package weather

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestURL(t *testing.T) {
	start, end, err := snapshot.Month("2025-03", Adapter.Zone)
	if err != nil {
		t.Fatal(err)
	}
	address := URL(start, end)
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u.Query().Get("$where"), "data_lectura >= '2025-02-28T23:00:00' AND data_lectura < '2025-03-31T22:00:00'") {
		t.Fatal(address)
	}
	pin := snapshot.Pin{File: "xema-2025-03.json", URL: strings.ReplaceAll(address, "+", "%20"), Catalogue: Catalogue}
	m, err := describe(pin, start)
	if err != nil || m.Input.URL != address || m.Transform != Version {
		t.Fatalf("%v %#v", err, m)
	}
	for _, v := range []string{address + "&key=secret", URL(start, end.Add(-time.Hour)), strings.Replace(address, "https:", "http:", 1)} {
		pin.URL = v
		if _, err := describe(pin, start); err == nil {
			t.Fatal("accepted wrong source")
		}
	}
	pin.URL = address
	pin.File = "xema-2025-04.json"
	if _, err := describe(pin, start); err == nil {
		t.Fatal("accepted wrong edition")
	}
}

func load(t *testing.T, month, body string) (*Index, snapshot.Manifest, error) {
	t.Helper()
	return loadSynthetic(t, month, "xema-"+month+".json", body, Adapter, Decode)
}

func loadSynthetic[T any](t *testing.T, month, name, body string, adapter snapshot.Adapter, decode func(snapshot.Manifest, []byte) (*T, error)) (*T, snapshot.Manifest, error) {
	t.Helper()
	dir := t.TempDir()
	pin := snapshot.Pin{Synthetic: true, File: name, SHA256: snapshot.Hash([]byte(body))}
	pins, err := json.Marshal(map[string]any{"access_date": "2026-12-18", "inputs": []snapshot.Pin{pin}})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, pin.File)
	manifest := filepath.Join(dir, "pins.json")
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, pins, 0600); err != nil {
		t.Fatal(err)
	}
	prepared, err := snapshot.Import(dir, manifest, file, month, adapter)
	if err != nil {
		return nil, snapshot.Manifest{}, err
	}
	m, b, err := snapshot.LoadIndex(dir, prepared.ID)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := decode(m, b)
	return idx, m, err
}

func row(utc, variable, flag, value string) string {
	return `{"codi_estacio":"X4","codi_variable":"` + variable + `","data_lectura":"` + utc + `:00.000","codi_base":"SH","codi_estat":"` + flag + `","valor_lectura":"` + value + `"}`
}

func TestHour(t *testing.T) {
	idx, m, err := load(t, "2026-01", "["+strings.Join([]string{
		row("2025-12-31T23:30", "32", "V", "-0.1"),
		row("2025-12-31T23:00", "32", "V", "0"),
		row("2025-12-31T23:00", "35", "V", "0.1"),
		row("2025-12-31T23:30", "35", "V", "0.2"),
		row("2026-01-01T00:00", "32", "V", "10"),
		row("2026-01-01T00:00", "35", "V", "0"),
		row("2026-01-01T00:30", "35", "V", "0"),
		strings.Replace(row("2026-01-01T01:00", "32", "", "1"), `"codi_estat":"",`, "", 1),
		row("2026-01-01T01:30", "32", "T", "1"),
		row("2026-01-01T01:00", "35", "V", "-1"),
		strings.Replace(row("2026-01-01T01:30", "35", "V", "1"), `"1"`, "null", 1),
	}, ",")+"]")
	if err != nil {
		t.Fatal(err)
	}
	if m.Counts != (snapshot.Counts{Rows: 7, InvalidValue: 1, MissingValue: 1}) || m.Excluded == nil || m.Excluded.MissingFlag != 1 || m.Excluded.RejectedFlag != 1 || m.Clock.Total != 11 || m.ObservedFirstUTC != "2025-12-31T23:00:00Z" || m.ObservedLastUTC != "2026-01-01T01:30:00Z" {
		t.Fatalf("unexpected receipt: %+v", m)
	}
	start, _, _ := snapshot.Month("2026-01", Adapter.Zone)
	h := idx.At("X4", start)
	if h.TemperatureC == nil || *h.TemperatureC != -0.05 || h.PrecipitationMM == nil || *h.PrecipitationMM != 0.3 || h.TemperatureCoverage.Valid != 2 || h.PrecipitationCoverage.Valid != 2 {
		t.Fatalf("first hour: %+v", h)
	}
	h = idx.At("X4", start.Add(time.Hour))
	if h.TemperatureC != nil || h.TemperatureCoverage != (Coverage{Valid: 1, Absent: 1}) || h.PrecipitationMM == nil || *h.PrecipitationMM != 0 {
		t.Fatalf("partial hour: %+v", h)
	}
	h = idx.At("X4", start.Add(2*time.Hour))
	if h.TemperatureC != nil || h.PrecipitationMM != nil || h.TemperatureCoverage != (Coverage{MissingFlag: 1, RejectedFlag: 1}) || h.PrecipitationCoverage != (Coverage{MissingValue: 1, InvalidValue: 1}) {
		t.Fatalf("unusable readings: %+v", h)
	}
	missing := Hour{TemperatureCoverage: Coverage{Absent: 2}, PrecipitationCoverage: Coverage{Absent: 2}}
	if idx.At("X4", start.Add(3*time.Hour)) != missing || idx.At("D5", start) != missing || idx.At("X4", start.Add(-time.Second)) != missing {
		t.Fatal("filled missing data")
	}
}

func TestClockTransitions(t *testing.T) {
	for _, tc := range []struct{ month, day, first, second string }{
		{"2026-03", "2026-03-29", "01:00+01:00", "03:00+02:00"},
		{"2026-10", "2026-10-25", "02:00+02:00", "02:00+01:00"},
	} {
		var rows []string
		for _, mins := range []string{"00", "30"} {
			rows = append(rows, row(tc.day+"T00:"+mins, "32", "V", "1"), row(tc.day+"T01:"+mins, "32", "V", "2"))
		}
		idx, _, err := load(t, tc.month, "["+strings.Join(rows, ",")+"]")
		if err != nil {
			t.Fatal(err)
		}
		for i, local := range []string{tc.first, tc.second} {
			at, err := time.Parse("2006-01-02T15:04Z07:00", tc.day+"T"+local)
			if err != nil {
				t.Fatal(err)
			}
			v := idx.At("X4", at).TemperatureC
			if v == nil || *v != float64(i+1) {
				t.Fatalf("wrong local hour %s %s", tc.day, local)
			}
		}
	}
}

func TestRejectedPages(t *testing.T) {
	valid := row("2026-01-01T00:00", "32", "V", "1")
	page := "[" + valid + "]"
	for _, tc := range []struct{ body, code string }{
		{"[" + valid + "," + valid + "]", "ambiguous_edition"},
		{"[]", "outside_coverage"},
		{"<html>", "unsupported_format"},
		{"[", "schema_changed"},
		{strings.Replace(page, "}", `,"codi_estat":"T"}`, 1), "schema_changed"},
		{page + "[]", "schema_changed"},
		{strings.Replace(page, "SH", "HO", 1), "schema_changed"},
		{strings.Replace(page, "00:00:00", "00:15:00", 1), "schema_changed"},
		{strings.Replace(page, "X4", "ZZ", 1), "schema_changed"},
		{strings.Replace(page, "32", "99", 1), "schema_changed"},
		{strings.Replace(page, "}", `,"unitat":"°F"}`, 1), "schema_changed"},
		{strings.Replace(page, "2026-01-01T00", "2026-01-31T23", 1), "outside_coverage"},
	} {
		_, _, err := load(t, "2026-01", tc.body)
		var e *snapshot.Error
		if !errors.As(err, &e) || e.Code != tc.code {
			t.Fatalf("%s: got %v, want %s", tc.body, err, tc.code)
		}
	}
}

func TestValues(t *testing.T) {
	for input, want := range map[string]int32{"0": 0, "0.00": 0, "-0.1": -1, "12.5000": 125, "15": 150} {
		s := observation{Variable: "32", Flag: "V", Value: input}.classify()
		if s.State != valid || s.Tenths != want {
			t.Fatalf("%s: %+v", input, s)
		}
	}
	for _, input := range []string{"-", "+", "NaN", "Inf", "0.01", "12.0.1", "12F", "-0.1", "1e-800", "999999999999999999999999"} {
		if s := (observation{Variable: "35", Flag: "V", Value: input}).classify(); s.State != invalidValue {
			t.Fatal(input)
		}
	}
}

func TestArchivedXEMA(t *testing.T) {
	start, end, err := snapshot.Month("2024-04", Adapter.Zone)
	if err != nil {
		t.Fatal(err)
	}
	address := archiveURL(start)
	pin := snapshot.Pin{File: ArchiveFile, URL: address, Catalogue: Catalogue}
	m, err := describe(pin, start)
	if err != nil || m.Parser != "xema-archive-json/v1" || m.Input.URL != address || !strings.Contains(address, "15000") {
		t.Fatal(m, err)
	}
	for _, v := range []string{URL(start, end), archiveURL(end), strings.Replace(address, "15000", "10000", 1), address + "&offset=1"} {
		pin.URL = v
		if _, err = describe(pin, start); err == nil {
			t.Fatal("accepted a different export")
		}
	}
	body := strings.ReplaceAll("["+row("2024-03-31T22:00", "35", "", "0")+","+row("2024-03-31T22:30", "35", "", "0")+"]", `"codi_estat":"",`, "")
	idx, m, err := loadSynthetic(t, "2024-04", ArchiveFile, body, Adapter, Decode)
	if err != nil || m.Clock.Total != 2 || m.Counts.Rows != 0 || m.Excluded.MissingFlag != 2 {
		t.Fatal(m, err)
	}
	if h := idx.At("X4", start); h.PrecipitationMM != nil || h.PrecipitationCoverage.MissingFlag != 2 {
		t.Fatal(h)
	}
}

func TestCityWeatherBoundary(t *testing.T) {
	start, end, err := snapshot.Month("2025-04", Adapter.Zone)
	if err != nil {
		t.Fatal(err)
	}
	profile := &snapshot.Profile{City: "girona", Title: "XEMA weather observations", Stations: []string{"XJ"}}
	adapter := CityAdapter("pack:girona:xema", profile)
	pin := snapshot.Pin{File: "girona-xema-2025-04.json", URL: stationURL(start, end, profile.Stations), Catalogue: Catalogue}
	m, err := adapter.Describe(pin, start)
	if err != nil || m.Profile.City != "girona" || m.Transform != Version || m.Parser != "xema-city-json/v1" {
		t.Fatal(m, err)
	}
	for _, stations := range [][]string{{"X4"}, {"XJ", "XJ"}, {"B!"}, {"XJ", "DM"}, {"XJ", "YJ", "YR", "YV"}} {
		bad := *profile
		bad.Stations = stations
		modified := pin
		if len(stations) > 1 || stations[0] == "B!" {
			modified.URL = stationURL(start, end, stations)
		}
		if _, err := CityAdapter(m.DatasetID, &bad).Describe(modified, start); err == nil {
			t.Fatal("unreviewed or duplicate stations", stations)
		}
	}
	// A changed file containing an otherwise valid Barcelona observation
	// must fail even if the request explicitly allowed a new digest.
	body := "[" + row("2025-04-04T00:00", "32", "V", "12.3") + "]"
	path := filepath.Join(t.TempDir(), pin.File)
	if err = os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m.Bytes = int64(len(body))
	if _, err := adapter.Read(f, &m, start, end); err == nil || !strings.Contains(err.Error(), "station") {
		t.Fatal(err)
	}
}
