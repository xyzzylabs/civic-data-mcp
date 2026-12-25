package weather

import (
	"errors"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func dailyFixture(t *testing.T, body string) (*DailyIndex, snapshot.Manifest, error) {
	t.Helper()
	return loadSynthetic(t, "2026-03", "2026"+DailySuffix, body, DailyAdapter, DecodeDaily)
}

func TestDailyLabels(t *testing.T) {
	body := dailyHeader + "\n" + `2026-03-29,NA,"X4","TM",-2.5
2026-03-29,NA,"X4","PPT",0
2026-03-29,NA,"X8","TM",NA
2026-03-29,NA,"X8","PPT",2.5
2026-03-30,"12:00:00","X8","TX",10.4
2026-04-01,NA,"X4","TM",7.5
2026-02-28,NA,"X4","PPT",5.5`
	idx, m, err := dailyFixture(t, body)
	if err != nil {
		t.Fatal(err)
	}
	if m.Clock.Total != 7 || m.Excluded.OutsideMonth != 2 || m.Excluded.OtherVariables != 1 || m.Counts.Rows != 3 || m.Counts.MissingValue != 1 || m.ObservedFirstUTC != "" || m.ObservedLastUTC != "" {
		t.Fatalf("incorrect receipt: %+v", m)
	}
	d := idx.Day("X4", "2026-03-29")
	if d.Date != "2026-03-29" || d.TM == nil || *d.TM != -2.5 || d.PPT == nil || *d.PPT != 0 {
		t.Fatal(d)
	}
	d = idx.Day("X8", "2026-03-29")
	if d.TM != nil || d.PPT == nil || *d.PPT != 2.5 {
		t.Fatal(d)
	}
	for _, date := range []string{"2026-02-28", "2026-03-30", "2026-04-01"} {
		if got := idx.Day("X4", date); got != (Day{Date: date}) {
			t.Fatal(got)
		}
	}
}

func TestDailyErrors(t *testing.T) {
	row := "2026-03-01,NA,X4,TM,NA"
	for _, tc := range []struct{ body, code string }{
		{row + "\n" + row, "ambiguous_edition"},
		{"2026-03-01,NA,X4,TM,NaN", "schema_changed"},
		{"2026-03-01,NA,X4,PPT,0x1p0", "schema_changed"},
		{"2026-03-01,08:00:00,X4,TM,1", "schema_changed"},
		{"2026-03-01,NA,YY,TM,1", "schema_changed"},
		{"2026-02-29,NA,X4,TM,1", "schema_changed"},
		{"2025-03-01,NA,X4,TM,1", "schema_changed"},
		{"2026-04-01,NA,X4,TM,1", "outside_coverage"},
		{"2026-03-01,NA,X4,TX,1", "outside_coverage"},
		{"<html>", "schema_changed"},
		{strings.Repeat(",", 1025), "budget_exceeded"},
		{strings.Repeat("x", 4<<20), "budget_exceeded"},
	} {
		_, _, err := dailyFixture(t, dailyHeader+"\n"+tc.body)
		var e *snapshot.Error
		if !errors.As(err, &e) || e.Code != tc.code {
			t.Fatalf("got %v, want %s", err, tc.code)
		}
	}
}

func TestDailySource(t *testing.T) {
	start, _, _ := snapshot.Month("2026-03", DailyAdapter.Zone)
	pin := snapshot.Pin{File: "2026" + DailySuffix, URL: "https://opendata-ajuntament.barcelona.cat/data/dataset/cf1de5ca-9d1c-424c-9543-8ab23e7f478e/resource/00000000-0000-0000-0000-000000000001/download?key=redacted", Catalogue: dailyCatalogue}
	m, err := describeDaily(pin, start)
	if err != nil || strings.Contains(m.Input.URL, "?") {
		t.Fatal(m, err)
	}
	pin.File = "2025" + DailySuffix
	if _, err := describeDaily(pin, start); err == nil {
		t.Fatal("wrong year")
	}
	pin.File = "2026" + DailySuffix
	pin.URL = strings.Replace(pin.URL, "cf1de5ca", "99999999", 1)
	if _, err := describeDaily(pin, start); err == nil {
		t.Fatal("other dataset")
	}
}
