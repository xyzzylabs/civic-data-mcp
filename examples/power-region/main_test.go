package main

import (
	"bytes"
	"encoding/csv"
	"io"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/service"
)

func TestGridReport(t *testing.T) {
	a := seat{"08001", "A", "A", 41.5, 2.1}
	b := seat{"08002", "B", "B", 41.6, 2.15}
	c := seat{"08003", "C", "C", 41.6, 2.18749}
	d := seat{"08004", "D", "D", 41.6, 2.18751}
	makeSeries := func(s seat, digest string) service.WeatherCoverage {
		return service.WeatherCoverage{Reanalysis: &service.Reanalysis{Point: s.query(), City: s.Code, SeriesSHA256: digest},
			Hours: 3, Stations: []service.StationCoverage{{Temperature: 3, Precipitation: 2, Complete: 2, Incomplete: 1}}, EvidenceID: "wx:" + s.Code}
	}
	series := []service.WeatherCoverage{makeSeries(b, "1"), makeSeries(a, "1")}
	var out bytes.Buffer
	if err := report(&out, []seat{d, c, b, a}, series); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&out).ReadAll()
	if err != nil || len(rows) != 5 || rows[2][7] != "direct" || rows[2][8] != b.Code ||
		rows[3][7] != "shared_grid" || rows[3][8] != a.Code || rows[3][13] != "2" || rows[3][17] != "wx:"+a.Code ||
		rows[4][7] != "unavailable" || rows[4][13] != "" || rows[4][17] != "" {
		t.Fatal(rows, err)
	}
	for _, invalid := range [][]service.WeatherCoverage{{series[0], makeSeries(a, "2")}, {series[0], series[0]}, {makeSeries(c, "1")}} {
		if report(io.Discard, []seat{a, b}, invalid) == nil {
			t.Fatal("expected conflicting, duplicate or unmatched series to fail")
		}
	}
	ambiguous := c
	ambiguous.Lon = 2.187499
	for _, bad := range [][]seat{{a, a}, {ambiguous}, nil} {
		if report(io.Discard, bad, nil) == nil {
			t.Fatal("expected invalid register to fail")
		}
	}
}
