package weather

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func portFixture(t *testing.T, month string, records []string) (*PortIndex, snapshot.Manifest, error) {
	t.Helper()
	// Mirror the quoted header, UTC clock and CRLF in the annual export.
	header := "\ufeff\"" + strings.ReplaceAll(portHeader, ",", "\",\"") + "\"\r\n"
	return loadSynthetic(t, month, month[:4]+PortSuffix, header+strings.Join(records, "\r\n")+"\r\n", PortAdapter, DecodePort)
}

func portRow(label time.Time, temp, rain string) string {
	return "\"" + label.UTC().Format(time.DateTime) + "\",1,2,3,4,5,1012," + temp + ",80,\"NAN\"," + rain
}

func portHour(start time.Time, temp, rain string) []string {
	var rows []string
	for i := 1; i <= 6; i++ {
		rows = append(rows, portRow(start.Add(time.Duration(i)*10*time.Minute), temp, rain))
	}
	return rows
}

func TestPortEndLabels(t *testing.T) {
	start, end, _ := snapshot.Month("2026-04", PortAdapter.Zone)
	rows := []string{
		portRow(start.Add(-time.Minute), "1", "1"), // Commissioning cadence outside the window.
		portRow(start, "99", "99"),                 // Last interval of March.
		portRow(end.Add(10*time.Minute), "99", "99"),
	}
	first := portHour(start, "-0.125", "0.1")
	first[5] = portRow(start.Add(time.Hour), "0.125", "0.2")
	rows = append(rows, first...)
	rows = append(rows, portHour(end.Add(-time.Hour), "20", "0")...)
	var hash string
	for i := 0; i < 2; i++ {
		idx, m, err := portFixture(t, "2026-04", rows)
		if err != nil {
			t.Fatal(err)
		}
		if m.Clock.Total != 15 || m.Excluded.OutsideMonth != 3 || m.Counts.Rows != 12 ||
			m.ObservedFirstUTC != "2026-03-31T22:10:00Z" || m.ObservedLastUTC != "2026-04-30T22:00:00Z" {
			t.Fatalf("incorrect bounds: %+v", m)
		}
		if i != 0 && m.IndexSHA256 != hash {
			t.Fatal("row order changed the index")
		}
		hash = m.IndexSHA256
		complete := Coverage{UsableUnflagged: 6}
		h := idx.At(start)
		if h.TemperatureC == nil || *h.TemperatureC != -0.5/6 || h.PrecipitationMM == nil || *h.PrecipitationMM != 0.7 || h.TemperatureCoverage != complete || h.PrecipitationCoverage != complete {
			t.Fatalf("first: %+v", h)
		}
		h = idx.At(end.Add(-time.Hour))
		if h.TemperatureC == nil || *h.TemperatureC != 20 || h.PrecipitationMM == nil || *h.PrecipitationMM != 0 {
			t.Fatalf("last: %+v", h)
		}
		for _, at := range []time.Time{start.Add(-time.Hour), start.Add(time.Hour), end} {
			if got := idx.At(at); got != (Hour{TemperatureCoverage: Coverage{Absent: 6}, PrecipitationCoverage: Coverage{Absent: 6}}) {
				t.Fatalf("unexpected values at %v: %+v", at, got)
			}
		}
		slices.Reverse(rows)
	}
}

func TestPortPartialHours(t *testing.T) {
	start, _, _ := snapshot.Month("2026-06", PortAdapter.Zone)
	rows := portHour(start, "2", "0")
	rows[0] = portRow(start.Add(10*time.Minute), "\"NAN\"", "0")
	rows[1] = portRow(start.Add(20*time.Minute), "Inf", "0")
	rows = append(rows, portHour(start.Add(time.Hour), "3", "0.2")...)
	rows[6] = portRow(start.Add(70*time.Minute), "3", "")
	rows[7] = portRow(start.Add(80*time.Minute), "3", "-0.1")
	rows[8] = portRow(start.Add(90*time.Minute), "3", "0.0001")
	rows = append(rows, portHour(start.Add(2*time.Hour), "1", "1")[:5]...)
	idx, m, err := portFixture(t, "2026-06", rows)
	if err != nil {
		t.Fatal(err)
	}
	if m.Counts != (snapshot.Counts{Rows: 12, MissingValue: 2, InvalidValue: 3}) {
		t.Fatal(m.Counts)
	}
	h := idx.At(start)
	if h.TemperatureC != nil || h.TemperatureCoverage != (Coverage{UsableUnflagged: 4, MissingValue: 1, InvalidValue: 1}) || h.PrecipitationMM == nil || *h.PrecipitationMM != 0 {
		t.Fatal(h)
	}
	h = idx.At(start.Add(time.Hour))
	if h.TemperatureC == nil || *h.TemperatureC != 3 || h.PrecipitationMM != nil || h.PrecipitationCoverage != (Coverage{UsableUnflagged: 3, MissingValue: 1, InvalidValue: 2}) {
		t.Fatal(h)
	}
	partial := Coverage{UsableUnflagged: 5, Absent: 1}
	if got := idx.At(start.Add(2 * time.Hour)); got != (Hour{TemperatureCoverage: partial, PrecipitationCoverage: partial}) {
		t.Fatal(got)
	}
}

func TestPortClockTransitions(t *testing.T) {
	for _, tc := range []struct {
		day, first, second string
		hours              int
	}{
		{"2026-03-29", "01:00+01:00", "03:00+02:00", 743},
		{"2026-10-25", "02:00+02:00", "02:00+01:00", 745},
	} {
		t.Run(tc.day, func(t *testing.T) {
			midnight, err := time.Parse(time.DateOnly, tc.day)
			if err != nil {
				t.Fatal(err)
			}
			rows := append(portHour(midnight, "8", "1"), portHour(midnight.Add(time.Hour), "9", "2")...)
			idx, _, err := portFixture(t, tc.day[:7], rows)
			if err != nil {
				t.Fatal(err)
			}
			if len(idx.hours) != tc.hours {
				t.Fatalf("elapsed hours: %d", len(idx.hours))
			}
			for i, local := range []string{tc.first, tc.second} {
				at, err := time.Parse("2006-01-02T15:04Z07:00", tc.day+"T"+local)
				if err != nil {
					t.Fatal(err)
				}
				h := idx.At(at)
				if h.TemperatureC == nil || *h.TemperatureC != float64(8+i) || h.PrecipitationMM == nil || *h.PrecipitationMM != float64(6*(i+1)) {
					t.Fatalf("%v: %+v", at, h)
				}
			}
		})
	}
}

func TestPortRejectsBadData(t *testing.T) {
	start, _, _ := snapshot.Month("2026-04", PortAdapter.Zone)
	label := start.Add(10 * time.Minute)
	r := portRow(label, "1", "2")
	for _, tc := range []struct {
		rows []string
		code string
	}{
		{[]string{r, r}, "ambiguous_edition"},
		{[]string{r, portRow(label, "3", "4")}, "ambiguous_edition"},
		{[]string{portRow(label.Add(time.Minute), "1", "2")}, "schema_changed"},
		{[]string{portRow(label.Add(time.Second), "1", "2")}, "schema_changed"},
		{[]string{portRow(label.AddDate(-1, 0, 0), "1", "2")}, "schema_changed"},
		{[]string{portRow(start, "1", "2")}, "outside_coverage"},
		{[]string{"<html>"}, "schema_changed"},
		{[]string{r + "\x00"}, "unsupported_format"},
		{[]string{strings.Repeat("x", 4097)}, "unsupported_format"},
	} {
		_, _, err := portFixture(t, "2026-04", tc.rows)
		var e *snapshot.Error
		if !errors.As(err, &e) || e.Code != tc.code {
			t.Fatalf("got %v, want %s", err, tc.code)
		}
	}
}

func TestPortSource(t *testing.T) {
	start, _, _ := snapshot.Month("2026-04", PortAdapter.Zone)
	const id = "00000000-0000-0000-0000-000000000001"
	pin := snapshot.Pin{File: "2026" + PortSuffix, Catalogue: portDescription + id}
	pin.URL = portDataset + "/resource/" + id + "/download/" + pin.File
	m, err := describePort(pin, start)
	if err != nil || m.Input != pin || m.DistributionID != id || m.Transform != PortVersion {
		t.Fatal(m, err)
	}
	for _, edit := range []func(*snapshot.Pin){
		func(p *snapshot.Pin) { p.File = "2025" + PortSuffix },
		func(p *snapshot.Pin) { p.URL += "?key=redacted" },
		func(p *snapshot.Pin) { p.URL = strings.Replace(p.URL, "https://", "http://", 1) },
		func(p *snapshot.Pin) { p.URL = strings.Replace(p.URL, id, "broken", 1) },
		func(p *snapshot.Pin) { p.URL = strings.Replace(p.URL, "/dataset/", "/other/", 1) },
		func(p *snapshot.Pin) { p.Catalogue = portDescription + "00000000-0000-0000-0000-000000000002" },
	} {
		p := pin
		edit(&p)
		if _, err := describePort(p, start); err == nil {
			t.Fatal("accepted wrong distribution")
		}
	}
}

func TestPortDecodeRejectsInconsistentHours(t *testing.T) {
	start, _, _ := snapshot.Month("2026-04", PortAdapter.Zone)
	idx, m, err := portFixture(t, "2026-04", portHour(start, "2", "0"))
	if err != nil {
		t.Fatal(err)
	}
	original := idx.hours[0]
	for _, edit := range []func(*Hour){
		func(h *Hour) { h.TemperatureC = nil },
		func(h *Hour) { h.TemperatureCoverage.Valid = 6 },
		func(h *Hour) { h.PrecipitationCoverage.Absent = 1 },
		func(h *Hour) { neg := -1.0; h.PrecipitationMM = &neg },
	} {
		idx.hours[0] = original
		edit(&idx.hours[0])
		data, err := json.Marshal(idx.hours)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodePort(m, data); err == nil {
			t.Fatal("accepted inconsistent coverage")
		}
	}
}
