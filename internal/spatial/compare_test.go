package spatial

import (
	"math"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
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
