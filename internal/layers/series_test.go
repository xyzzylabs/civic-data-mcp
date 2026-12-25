package layers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func TestSeriesMonitorHours(t *testing.T) {
	dir, root := t.TempDir(), t.TempDir()
	if err := fixture.Write(dir, fixture.Rows); err != nil {
		t.Fatal(err)
	}
	for i, profile := range []snapshot.Adapter{noise.Profile, noise.LevelProfile, noise.EnergyProfile} {
		s, err := snapshot.Import(root, filepath.Join(dir, "inputs.json"), filepath.Join(dir, fixture.Stem+".zip"), "2026-01", profile)
		if err != nil {
			t.Fatal(err)
		}
		q := Request{IDs: []string{s.ID}, Grain: "hour", Start: "2026-01-02T00:00:00+01:00", End: "2026-01-02T02:00:00+01:00"}
		r, _, err := Join(root, q)
		if err != nil {
			t.Fatal(err)
		}
		l := r.Layers[0]
		if l.Summary.Records != 3 || l.OutOfTime != 1 || r.Joint != 2 || r.Rows[0].Cells[0].Records != 2 || r.Rows[1].Cells[0].Records != 1 {
			t.Fatal(l)
		}
		if got := l.Summary.Metrics["minute_rows"]; i == 0 && got != 0 || i > 0 && got != 4 {
			t.Fatal(got)
		}
		q.Lat, q.Lon, q.Radius = 41.38, 2.17, 500
		if _, _, err := Join(root, q); err == nil {
			t.Fatal("accepted noise without equipment for an area filter")
		}
	}
}

func TestSeriesFreshStock(t *testing.T) {
	var h stationHour
	var c Cell
	v := bicing.Observation{State: 1, Updated: 1000, Reported: 999, Bikes: 10}
	h.add(v)
	v.Bikes = 0
	h.add(v)
	v.Bikes = 9
	v.Reported = 1 // stale update cannot overwrite a fresh zero
	h.add(v)
	h.measure(&c)
	if c.Metrics["status_updates"] != 3 || c.Metrics["fresh_updates"] != 2 || c.Metrics["empty_station_hours"] != 1 || c.Metrics["bikes_sum"] != 0 {
		t.Fatal(c)
	}
	v.Bikes = -1
	v.Reported = 999
	h.add(v)
	c = Cell{}
	h.measure(&c)
	if _, ok := c.Metrics["bikes_sum"]; ok || c.Metrics["missing_bike_station_hours"] != 1 || c.Metrics["fresh_station_hours"] != 1 {
		t.Fatal(c)
	}
}

func TestSeriesWeatherPrecision(t *testing.T) {
	var c Cell
	temp, dry, wet := 20.5, 0.0, 0.013
	addWeather(&c, weather.Hour{TemperatureC: &temp}, "dispensari")
	if _, ok := c.Metrics["zero_precipitation_hours"]; ok {
		t.Fatal(c)
	}
	addWeather(&c, weather.Hour{TemperatureC: &temp, PrecipitationMM: &dry}, "dispensari")
	addWeather(&c, weather.Hour{PrecipitationMM: &wet}, "dispensari")
	if c.Metrics["complete_hours"] != 1 || c.Metrics["zero_precipitation_hours"] != 1 || c.Metrics["positive_precipitation_hours"] != 1 || c.Metrics["precipitation_thousandths_mm"] != 13 {
		t.Fatal(c)
	}
	wet = 0.3
	addWeather(&c, weather.Hour{PrecipitationMM: &wet}, "xema")
	if c.Metrics["precipitation_tenths_mm"] != 3 {
		t.Fatal(c)
	}
}

func TestSeriesLocationGuards(t *testing.T) {
	r := run{area: Area{Lat: 41.38, Lon: 2.17, Radius: 500}, q: Request{Station: "X4"}, refs: map[string]int{}}
	a := accumulator{Layer: &Layer{}, run: &r}
	if err := a.checkLocations("positions", "2025-04"); err == nil {
		t.Fatal("missing Bicing location reference")
	}
	a.refs["positions"] = 0
	a.sources = []source{{Snapshot: snapshot.Snapshot{Source: snapshot.Manifest{DeclaredMonth: "2024-04"}}}}
	if err := a.checkLocations("positions", "2025-04"); err == nil {
		t.Fatal("wrong location month")
	}
	if _, err := a.weatherLocation("dispensari"); err == nil {
		t.Fatal("implicit port context")
	}
	if _, err := a.weatherLocation("daily"); err == nil {
		t.Fatal("daily weather without station location")
	}
	a.q.Context = true
	if state, err := a.weatherLocation("dispensari"); err != nil || state != inside || a.Scope != "time_only" {
		t.Fatal(state, err)
	}
	a.refs["variables"] = 1
	a.data.variables = map[string]string{"32": "°C", "35": "cm"}
	if _, err := a.weatherLocation("xema"); err == nil {
		t.Fatal("incompatible precipitation units")
	}
	a.data.variables["35"] = "mm"
	a.refs["stations"] = 2
	a.data.stations = map[string]int{"X4": outside}
	if state, err := a.weatherLocation("xema"); err != nil || state != outside || a.Scope != "area" {
		t.Fatal(state, err)
	}
	delete(a.data.stations, "X4")
	if state, err := a.weatherLocation("daily"); err != nil || state != noPoint {
		t.Fatal(state, err)
	}
}

// Monthly sums below are independent aggregates of the existing
// query_spatial reference pages for the same circle and April 2025.
func TestSeriesReference(t *testing.T) {
	path := os.Getenv("CIVIC_INVENTORY")
	if path == "" {
		t.Skip("set CIVIC_INVENTORY and CIVIC_STORE for the monthly series check")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries []snapshot.Snapshot
	if err = json.Unmarshal(body, &entries); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, s := range entries {
		kind, _ := capability(s.Source)
		selected := s.Source.DeclaredMonth == "2025-04" && (kind != "noise" || s.Source.Transform == snapshot.EnergyTransform)
		if selected || kind == "stations" || kind == "variables" {
			ids[kind] = s.ID
		}
		if s.Source.DeclaredMonth == "2024-04" && kind == "xema" {
			ids["unflagged"] = s.ID
		}
	}
	root := os.Getenv("CIVIC_STORE")
	q := Request{Grain: "hour", Start: "2024-04-01T00:00:00+02:00", End: "2024-05-01T00:00:00+02:00", Station: "X4", Lat: 41.387, Lon: 2.17, Radius: 500, Context: true}
	q.IDs = []string{ids["unflagged"], ids["stations"], ids["variables"]}
	r, _, err := Join(root, q)
	if err != nil {
		t.Fatal(err)
	}
	if r.Joint != 0 || r.Layers[0].Summary.Records != 0 || r.Layers[0].Scope != "area" || len(r.Layers[0].Summary.Metrics) != 0 {
		t.Fatal(r.Layers[0])
	}
	if ids["dispensari"] == "" || ids["xema"] == "" {
		t.Log("separate Dispensari and 2025 XEMA captures unavailable")
		return
	}
	q.Start, q.End = "2025-04-01T00:00:00+02:00", "2025-05-01T00:00:00+02:00"
	q.IDs = []string{ids["bicing"], ids["noise"], ids["dispensari"], ids["xema"], ids["daily"], ids["equipment"], ids["positions"], ids["variables"], ids["stations"]}
	r, _, err = Join(root, q)
	if err != nil {
		t.Fatal(err)
	}
	l := r.Layers
	t.Logf("reporting station-hours %d, monitor-hours %d, joint hours %d", l[0].Summary.Records, l[1].Summary.Records, r.Joint)
	if r.Joint != 48 || r.Buckets != 720 || l[0].Summary.Metrics["fresh_station_hours"] != 11176 || l[0].Summary.Metrics["bikes_sum"] != 91145 || r.Rows[12].Cells[0].Metrics["bikes_sum"] != 209 {
		t.Fatal(l[0])
	}
	if l[1].Summary.Metrics["complete_monitor_hours"] != 717 || r.Rows[12].Cells[1].Metrics["minute_rows"] != 60 {
		t.Fatal(l[1])
	}
	if l[2].Scope != "time_only" || l[2].Summary.Records != 720 || l[2].Summary.Metrics["positive_precipitation_hours"] != 16 || l[2].Summary.Metrics["precipitation_thousandths_mm"] != 8400 {
		t.Fatal(l[2])
	}
	if l[3].Scope != "area" || l[3].Summary.Records != 48 || l[3].Summary.Metrics["zero_precipitation_hours"] != 48 {
		t.Fatal(l[3])
	}
	if l[4].Summary.Metrics["complete_days"] != 30 || len(l[4].Context) != 30 || r.Rows[0].Cells[4] != nil {
		t.Fatal(l[4])
	}
}
