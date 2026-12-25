package spatial

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/railbike"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestRailContextSpatial(t *testing.T) {
	for _, q := range []RailContextRequest{
		{Radius: 500},
		{Radius: 500, NoiseID: "n"},
		{Radius: 500, EquipmentID: "e"},
		{Radius: 500, StatusID: "s"},
		{Radius: 500, InfoID: "i"},
		{Radius: 500, StatusID: "s", InfoID: "i", BikeID: "b"},
		{Radius: 500, Station: "X4"},
		{Radius: 500, WeatherID: "w"},
		{Radius: 500, WeatherID: "w", Station: "XX"},
		{Radius: 500, WeatherID: "w", Station: weather.PortStation, WeatherRadius: 500},
		{Radius: 500, WeatherID: "w", Station: PowerBarcelona, WeatherRadius: 500},
		{Radius: 500, WeatherID: "w", Station: "D5", WeatherRadius: 50001},
		{Radius: 500, WeatherID: "w", Station: "X4", WeatherRadius: -1},
		{Radius: 500, BikeID: "b", WeatherRadius: 500},
		{Radius: 10001, BikeID: "b"},
		{Radius: math.NaN(), BikeID: "b"},
		{BikeID: "b"},
	} {
		if _, err := q.spatial(); err == nil {
			t.Errorf("accepted invalid request %+v", q)
		} else {
			code(t, err, "invalid_request")
		}
	}

	q := RailContextRequest{
		Start: "2026-10-25T02:00:00+02:00", End: "2026-10-25T03:00:00+01:00",
		Radius: 10000, WeatherRadius: 50000, WeatherID: "w", Station: "X8",
		NoiseID: "n", EquipmentID: "e", StatusID: "s", InfoID: "i",
	}
	s, err := q.spatial()
	want := SpatialRequest{
		Start: q.Start, End: q.End, Timezone: "Europe/Madrid", Grain: "hour", Limit: 1,
		Policy: "observed", CRS: "EPSG:4326", Radius: 10000, WeatherID: "w", Station: "X8",
		NoiseID: "n", EquipmentID: "e", StatusID: "s", InfoID: "i",
	}
	if err != nil || s != want {
		t.Fatalf("got %+v, %v", s, err)
	}
	if _, hours, _, _, err := s.window(); err != nil || hours != 2 {
		t.Fatal("expected both autumn hours", hours, err)
	}
}

func TestRailContextWeatherRadius(t *testing.T) {
	// The test anchor is about 111 m north of X4.
	a := rail.Anchor{At: "2026-10-25T01:34:29Z", Lat: 41.38486, Lon: 2.16774}
	q := RailContextRequest{Radius: 100, WeatherID: "w", Station: "X4"}
	l := layers{weather: &weather.Index{}}
	at := func() ContextRow {
		t.Helper()
		base, err := q.spatial()
		if err != nil {
			t.Fatal(err)
		}
		row, err := q.at(&l, nil, base, a)
		if err != nil {
			t.Fatal(err)
		}
		if row.Event != a || row.GBFS != nil || row.Hour.Start != "2026-10-25T02:00:00+01:00" {
			t.Fatalf("wrong anchor or elapsed hour %+v", row)
		}
		return row
	}
	out := at()
	if out.WeatherScope != "station_outside_radius" || out.Hour.Weather != nil || out.WeatherDistance == nil || math.Abs(*out.WeatherDistance-111.195) > 0.1 {
		t.Fatalf("outside radius %+v", out)
	}
	// A weather-only override includes the exact boundary, independent of the local radius.
	q.WeatherRadius = *out.WeatherDistance
	in := at()
	if in.WeatherScope != "station_in_radius" || in.Hour.Weather == nil || in.Hour.Weather.TemperatureCoverage.Absent != 2 {
		t.Fatalf("inside radius with missing readings %+v", in)
	}
	q.Radius, q.WeatherRadius = 500, 100
	if row := at(); row.Hour.Weather != nil || row.WeatherScope != "station_outside_radius" {
		t.Fatalf("ignored narrower weather radius %+v", row)
	}
	q.Station, q.WeatherRadius, l = weather.PortStation, 0, layers{port: &weather.PortIndex{}}
	if row := at(); row.WeatherDistance != nil || row.WeatherScope != "explicit_hourly_reference" || row.Hour.Weather == nil {
		t.Fatalf("named reference %+v", row)
	}
}

func TestRailContextGBFSStocks(t *testing.T) {
	dir := t.TempDir()
	info := []byte(`{"version":"3.0","last_updated":"2026-10-25T01:04:00Z","data":{"stations":[{"station_id":"1","lat":41.38,"lon":2.16}]}}`)
	status := []byte(`{"version":"3.0","last_updated":"2026-10-25T01:04:01Z","data":{"stations":[
        {"station_id":"1","last_reported":"2026-10-25T01:01:00Z","is_installed":true,"is_renting":true,"is_returning":true,"num_vehicles_available":0,"num_docks_available":8}
    ]}}`)
	i, s := filepath.Join(dir, "info.json"), filepath.Join(dir, "status.json")
	for name, b := range map[string][]byte{i: info, s: status} {
		if err := os.WriteFile(name, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	receipt, err := railbike.Import(dir, i, s, snapshot.Hash(info), snapshot.Hash(status))
	if err != nil {
		t.Fatal(err)
	}
	idx, err := railbike.Load(dir, receipt.ID)
	if err != nil {
		t.Fatal(err)
	}
	q := RailContextRequest{Radius: 1, BikeID: receipt.ID}
	base, err := q.spatial()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		at                   string
		lat                  float64
		published            bool
		within, fresh, stale int
		bikes, docks         string
	}{
		{"2026-10-25T02:04:00+01:00", 41.38, false, 0, 0, 0, "null", "null"},
		{"2026-10-25T01:04:01Z", 41.38, true, 1, 1, 0, "0", "8"},
		{"2026-10-25T01:16:00Z", 41.38, true, 1, 1, 0, "0", "8"},
		{"2026-10-25T01:16:01Z", 41.38, true, 1, 0, 1, "null", "null"},
		{"2026-10-25T01:05:00Z", 41.381, true, 0, 0, 0, "null", "null"},
	} {
		a := rail.Anchor{At: tc.at, Lat: tc.lat, Lon: 2.16}
		row, err := q.at(&layers{}, idx, base, a)
		b := row.GBFS
		if err != nil || b == nil || b.Published != tc.published || b.Within != tc.within || b.Fresh != tc.fresh || b.Stale != tc.stale || row.Hour.Bicing != nil {
			t.Fatalf("%s: %+v, %v", tc.at, b, err)
		}
		// Verify the wire representation distinguishes missing stock from a measured zero.
		raw, err := json.Marshal(b)
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(raw, &fields) != nil || string(fields["bikes"]) != tc.bikes || string(fields["docks"]) != tc.docks {
			t.Fatalf("%s: %s, %v", tc.at, raw, err)
		}
	}
	_, err = q.at(&layers{}, idx, base, rail.Anchor{At: "2026-10-25T02:00:00"})
	code(t, err, "invalid_request")
}
