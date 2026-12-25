package layers

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

func periodLocation(t *testing.T) *time.Location {
	t.Helper()
	l, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNativePeriods(t *testing.T) {
	zone := periodLocation(t)
	for _, tc := range []struct {
		kind, grain, fields, start, end string
	}{
		{"traffic", "hour", "1|20240401095959", "2024-04-01 09+02", "2024-04-01 10+02"},
		{"travel", "hour", "1|1|20240331015959", "2024-03-31 01+01", "2024-03-31 03+02"},
		{"league", "hour", "1|2|2024-04-04 22:30:00Z", "2024-04-05 00+02", "2024-04-05 01+02"},
		{"league", "hour", "1|2|2024-10-27 00:30:00Z", "2024-10-27 02+02", "2024-10-27 02+01"},
		{"agenda", "day", "|||||||||2026-03-29T12:00:00+02:00|", "2026-03-29 00+01", "2026-03-30 00+02"},
		{"agenda", "day", "|||||||||2026-03-28T12:00:00+01:00|2026-03-29T03:00:00+02:00", "2026-03-28 00+01", "2026-03-30 00+02"},
		{"city-air", "day", "||||||2024|10|27", "2024-10-27 00+02", "2024-10-28 00+01"},
		{"electricity", "day", "2024|2024-01-31|08001|sector|No consta", "2024-01-31 00+01", "2024-02-01 00+01"},
		{"culture", "day", "1|2024-02-29T00:00:00.000|2024-03-01T00:00:00.000", "2024-02-29 00+01", "2024-03-02 00+01"},
		{"festivals", "day", "2024||||||28/12/2024|02/01/2025", "2024-12-28 00+01", "2025-01-03 00+01"},
		{"festivities", "day", "|||||05/01/2024|05/01/2024", "2024-01-05 00+01", "2024-01-06 00+01"},
		{"holidays", "day", "20260101|20260102", "2026-01-01 00+01", "2026-01-02 00+01"},
		{"local", "day", "2024|2024-01-01T00:00:00.000", "2024-01-01 00+01", "2024-01-02 00+01"},
		{"region", "day", "2024|2024-04-01T00:00:00.000", "2024-04-01 00+02", "2024-04-02 00+02"},
		{"incidents", "month", "||||||2024|4", "2024-04-01 00+02", "2024-05-01 00+02"},
		{"gauge-values", "month", "2025|1001| 03 ", "2025-03-01 00+01", "2025-04-01 00+02"},
		{"passengers", "month", "2024|202402|2", "2024-02-01 00+01", "2024-03-01 00+01"},
		{"vessels", "month", "2024|202412|12", "2024-12-01 00+01", "2025-01-01 00+01"},
		{"auditoriums", "year", "2024", "2024-01-01 00+01", "2025-01-01 00+01"},
		{"concerts", "year", "2024", "2024-01-01 00+01", "2025-01-01 00+01"},
		{"grec", "year", "2024", "2024-01-01 00+01", "2025-01-01 00+01"},
		{"merce", "year", "Activity|2024", "2024-01-01 00+01", "2025-01-01 00+01"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			start, end, ok := Period(tc.kind, strings.Split(tc.fields, "|"), zone)
			const f = "2006-01-02 15-07"
			if !ok || Grain(tc.kind) != tc.grain || start.Format(f) != tc.start || end.Format(f) != tc.end || start.Minute() != 0 || end.Minute() != 0 || start.Second() != 0 || end.Second() != 0 || !end.After(start) {
				t.Fatal(Grain(tc.kind), start, end, ok)
			}
		})
	}
}

func TestUnknownPeriods(t *testing.T) {
	zone := periodLocation(t)
	for _, kind := range []string{"ckan", "socrata", "variables", "stations", "road-map", "gauge-sites", "districts", "unknown"} {
		if Grain(kind) != "" {
			t.Fatal("assigned a grain to reference data", kind)
		}
	}
	if Grain("air-summary") != "month" {
		t.Fatal("wrong grain for the declared aggregate month")
	}
	for _, tc := range []struct{ kind, fields string }{
		{"air-summary", "08019004|2024-01-01"}, {"traffic", "1|20240331023000"}, {"travel", "1|1|20241027021500"}, {"traffic", "1|20240431000000"}, {"travel", "1|1|2024"}, {"league", "||2024-04-01T01:02:03"}, {"electricity", "2024|2024-06-31"}, {"agenda", "||||||||estimated|2026-03-28T12:00:00+01:00|"}, {"agenda", "||||||||||2026-03-28T12:00:00+01:00"}, {"culture", "1|2024-06-02T00:00:00.000|2024-06-01T00:00:00.000"}, {"festivities", "|||||01/01/2024|bad"}, {"holidays", "20240101|20240101"}, {"holidays", "|20260102"}, {"local", "2024|"}, {"gauge-values", "2024|1001|13"}, {"concerts", ""}, {"city-air", ""}, {"unknown", "2024"},
	} {
		if _, _, ok := Period(tc.kind, strings.Split(tc.fields, "|"), zone); ok {
			t.Errorf("%s unexpectedly placed %s", tc.kind, tc.fields)
		}
	}
}

func TestPrivatePeriods(t *testing.T) {
	path := os.Getenv("CIVIC_INVENTORY")
	if path == "" {
		t.Skip("set CIVIC_INVENTORY and CIVIC_STORE to exercise the installed collection")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var ss []snapshot.Snapshot
	if err = json.Unmarshal(b, &ss); err != nil {
		t.Fatal(err)
	}
	zone := periodLocation(t)
	for _, s := range ss {
		if s.Source.Transform != tabular.Version {
			continue
		}
		kind := strings.TrimSuffix(strings.TrimPrefix(s.Source.Parser, "native-"), "/v1")
		if Grain(kind) == "" || kind == "air-summary" {
			continue
		}
		m, idx, raw, err := snapshot.LoadSource(os.Getenv("CIVIC_STORE"), s.ID)
		if err != nil {
			t.Fatal(err)
		}
		var okCount, unknown, missing, estimated, open, cross int
		var first, last time.Time
		_, err = tabular.Visit(m, idx, raw, func(row []string) error {
			a, b, ok := Period(kind, row, zone)
			if kind == "agenda" {
				if row[8] != "" {
					estimated++
				}
				if row[9] == "" {
					missing++
				}
				if row[9] != "" && row[10] == "" && ok {
					open++
				}
			}
			if !ok {
				unknown++
				return nil
			}
			if a.Year() != b.Add(-time.Second).Year() {
				cross++
			}
			if first.IsZero() || a.Before(first) {
				first = a
			}
			if last.IsZero() || b.After(last) {
				last = b
			}
			if !b.After(a) || a.Minute() != 0 || b.Minute() != 0 {
				t.Fatal("bad dates", m.Input.File)
			}
			okCount++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s usable=%d unknown=%d missing=%d estimated=%d open=%d cross=%d [%s, %s)", m.Input.File, okCount, unknown, missing, estimated, open, cross, first.Format(time.DateOnly), last.Format(time.DateOnly))
		if okCount == 0 || okCount+unknown != m.Clock.Total || unknown > 0 && kind != "agenda" && kind != "culture" {
			t.Error("unexpected counts")
		}
	}
}
