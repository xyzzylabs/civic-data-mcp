package service

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
	"github.com/xyzzylabs/civic-data-mcp/internal/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/weather"
)

func compareQuery() CompareRequest {
	return CompareRequest{
		Lat: 41.387, Lon: 2.17, CRS: "EPSG:4326", Radius: 500, Timezone: "Europe/Madrid", Grain: "hour",
		StatusID: "status", InfoID: "info", WeatherID: "hourly", Station: "X4",
		First:  Period{"2026-01-02T00:00:00+01:00", "2026-01-02T03:00:00+01:00", "wet"},
		Second: Period{"2026-01-02T00:00:00+01:00", "2026-01-02T03:00:00+01:00", "dry"},
	}
}

func TestComparisonWindows(t *testing.T) {
	for _, edit := range []func(*CompareRequest){
		func(q *CompareRequest) { q.First.Precipitation = "dry" },
		func(q *CompareRequest) { q.Second.Precipitation = "" },
		func(q *CompareRequest) { q.Second.Precipitation = "unknown" },
		func(q *CompareRequest) { q.First.Start = q.First.End },
		func(q *CompareRequest) { q.Second.End = "2026-01-02T03:00:00+02:00" },
		func(q *CompareRequest) { q.WeatherID, q.Station = "", "" },
		func(q *CompareRequest) { q.MonitorID = "extra" },
		func(q *CompareRequest) { q.NoiseID, q.EquipmentID = "x", "y" },
		func(q *CompareRequest) { q.Radius = 0 },
	} {
		q := compareQuery()
		edit(&q)
		_, _, err := q.windows()
		code(t, err, "invalid_request")
	}
	q := compareQuery()
	q.Second = Period{"2026-02-01T00:00:00+01:00", "2026-02-02T00:00:00+01:00", ""}
	_, _, err := q.windows()
	code(t, err, "outside_coverage")
	// Adjacent elapsed hours with the same local clock label are disjoint.
	q.First = Period{"2026-10-25T02:00:00+02:00", "2026-10-25T02:00:00+01:00", ""}
	q.Second = Period{q.First.End, "2026-10-25T03:00:00+01:00", ""}
	_, spans, err := q.windows()
	if err != nil || spans[1].end.Sub(spans[0].start) != 2*time.Hour || q.First.Precipitation != "any" || q.Policy != "observed" {
		t.Fatal(spans, err, q)
	}
}

func TestComparisonDenominators(t *testing.T) {
	var dry, wet, any periodGroup
	for i, rain := range []*float64{nil, floatPtr(0), floatPtr(0), floatPtr(0.01)} {
		w := &weather.Hour{PrecipitationMM: rain}
		h := sample{at: time.Date(2026, 1, 1, i, 0, 0, 0, time.UTC)}
		if i == 1 {
			h.stock = map[string]int{"a": 0}
			h.bikes = new(int)
		}
		if i == 2 {
			h.level = floatPtr(0)
		}
		dry.add(h, "dry", w)
		wet.add(h, "wet", w)
		any.add(h, "any", w)
	}
	a, b := dry.summary(), wet.summary()
	if a.Selected != 2 || a.Unknown != 1 || a.Other != 1 || a.BikesHours != 1 || a.StationHours != 1 || a.NoiseHours != 1 || *a.LAeq != 0 || *a.Bikes != 0 || *a.PerStation != 0 || *a.EmptyShare != 1 {
		t.Fatal(a)
	}
	if b.Selected != 1 || b.Unknown != 1 || b.Other != 2 || b.Bikes != nil || b.LAeq != nil || any.summary().Selected != 4 {
		t.Fatal(b)
	}
	if d := difference(a.Measures, b.Measures); d != (Measures{}) {
		t.Fatal(d)
	}
}

func TestMatchedHours(t *testing.T) {
	h := func(day, hour int, db float64, stock map[string]int) sample {
		n := 0
		for _, b := range stock {
			n += b
		}
		return sample{time.Date(2026, 1, day, hour, 0, 0, 0, time.UTC), &n, stock, &db}
	}
	first := []sample{
		h(2, 0, 0, map[string]int{"a": 1, "b": 9}),
		h(9, 0, 0, map[string]int{"a": 3}),
		h(2, 1, 10, map[string]int{"d": 6}),
		h(2, 2, 70, map[string]int{"d": 20}),
	}
	second := []sample{
		h(16, 0, 0, map[string]int{"a": 4}),
		h(23, 0, 10, map[string]int{"b": 8}),
		h(16, 1, 0, map[string]int{"c": 0}),
		h(17, 2, 20, map[string]int{"d": 2}), // Wrong weekday.
	}
	m := matchHours(first, second)
	if x := m.PerStation; x.FirstHours != 3 || x.SecondHours != 3 || x.Pairs != 5 || math.Abs(*x.First-14.0/3) > 1e-10 || *x.Second != 4 {
		t.Fatal(x)
	}
	// One first hour has no station in common and the second can only use a.
	if x := m.Common; x.FirstHours != 2 || x.SecondHours != 2 || x.Pairs != 3 || x.StationPairs != 3 || *x.First != 4 || *x.Second != 5 || *x.Difference != -1 {
		t.Fatal(x)
	}
	if m.CommonEmpty.StationPairs != 3 || *m.CommonEmpty.Second != 0 || *m.EmptyShare.Second != 1.0/3 {
		t.Fatal(m)
	}
	// First energies 1,1,10 and matched energies 5.5,5.5,1.
	if x := m.LAeq; x.Pairs != 5 || math.Abs(*x.Second-10*math.Log10(4)) > 1e-10 || math.Abs(*x.Difference) > 1e-10 {
		t.Fatal(x)
	}
	if x := matchHours(first, nil); x != (MatchedMeasures{}) {
		t.Fatal(x)
	}
}

func TestCompareSourceAndReceipt(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	if err := fixture.Write(dir, fixture.Rows); err != nil {
		t.Fatal(err)
	}
	importer := func(name, body string, adapter snapshot.Adapter) string {
		file, pins := filepath.Join(dir, name), filepath.Join(dir, "inputs.json")
		if body != "" {
			p := snapshot.Pin{File: name, Synthetic: true, SHA256: snapshot.Hash([]byte(body))}
			b, _ := json.Marshal(map[string]any{"access_date": "2026-02-01", "inputs": []snapshot.Pin{p}})
			if err := os.WriteFile(file, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(pins, b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		s, err := snapshot.Import(root, pins, file, "2026-01", adapter)
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	q := compareQuery()
	q.StatusID, q.InfoID = "", ""
	q.MonitorID = "A"
	q.NoiseID = importer(fixture.Stem+".zip", "", noise.EnergyProfile)
	old := importer(fixture.Stem+".zip", "", noise.LevelProfile)
	q.EquipmentID = importer(equipment.Filename, equipment.Header+"\nA,1,C,Test,1,1,Test,1,Test,41.387,2.17,2025-01-01,,TEST\n", equipment.Adapter)
	q.WeatherID = importer("2026"+weather.DailySuffix, "DATA_LECTURA,DATA_EXTREM,CODI_ESTACIO,ACRÒNIM,VALOR\n2026-01-02,NA,X4,PPT,0\n", weather.DailyAdapter)
	_, err := ComparePeriods(root, q)
	code(t, err, "unsupported_edition")
	q.WeatherID = importer("xema-2026-01.json", `[
 {"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-01-01T23:00:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"0"},
 {"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-01-01T23:30:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"0"}
 ]`, weather.Adapter)
	alt := q
	alt.NoiseID = old
	_, err = ComparePeriods(root, alt)
	code(t, err, "unsupported_edition")
	alt = q
	alt.MonitorID = "other"
	_, err = ComparePeriods(root, alt)
	code(t, err, "invalid_request")
	c, err := ComparePeriods(root, q)
	if err != nil || c.First.Selected != 0 || c.Second.Selected != 1 || c.Second.Unknown != 2 || c.Second.LAeq != nil || c.Difference.LAeq != nil {
		t.Fatal(c, err)
	}
	id := c.EvidenceID

	for _, bad := range []string{"cmp1.invalid", id[:len(id)-64] + strings.Repeat("0", 64)} {
		_, err = GetEvidence(root, Lookup{bad})
		code(t, err, "evidence_unavailable")
	}
	file := filepath.Join(root, q.WeatherID, "source.json")
	if err = os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = GetEvidence(root, Lookup{id})
	code(t, err, "digest_mismatch")
}
