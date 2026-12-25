package layers

import (
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
)

func TestPowerScope(t *testing.T) {
	for _, tc := range []struct {
		q     Request
		kinds []string
		ok    bool
	}{
		{Request{Grain: "hour"}, []string{"power"}, true},
		{Request{Grain: "snapshot", Radius: 500, Context: true}, []string{"air", "power"}, false},
		{Request{Radius: 500}, []string{"air", "power"}, false},
		{Request{Radius: 500, Context: true}, []string{"power"}, false},
		{Request{Radius: 500, Context: true}, []string{"dispensari", "power"}, false},
		{Request{Radius: 500, Context: true}, []string{"air", "power"}, true},
		{Request{District: "02", Context: true}, []string{"power", "districts"}, false},
		{Request{District: "02", Context: true}, []string{"power", "noise", "equipment", "districts"}, true},
		{Request{PairRadius: 500}, []string{"power", "schools", "air"}, false},
		{Request{PairRadius: 500, Context: true}, []string{"power", "schools", "air"}, true},
	} {
		if err := ValidatePowerScope(tc.q, tc.kinds); (err == nil) != tc.ok {
			t.Errorf("%+v %v: %v", tc.q, tc.kinds, err)
		}
	}
	// A co-selected station outside the circle must never mask the model.
	r := run{q: Request{Station: "AA", Context: true}, area: Area{Radius: 500}, refs: map[string]int{"xema-stations": 1}, data: references{stations: map[string]int{"AA": outside}}}
	a := accumulator{run: &r, Layer: &Layer{}}
	if got, err := a.weatherLocation("power"); err != nil || got != inside || a.Scope != "time_only" || pointKind("power") {
		t.Fatalf("power location %d scope %s: %v", got, a.Scope, err)
	}
	if got, err := a.weatherLocation("xema"); err != nil || got != outside || a.Scope != "area" {
		t.Fatalf("station location %d scope %s: %v", got, a.Scope, err)
	}
}

func TestPowerHourPrecisionAndCompleteness(t *testing.T) {
	var c Cell
	temp, dry, trace, rain := 11.36, 0.0, 0.01, 1.26
	addWeather(&c, weather.Hour{TemperatureC: &temp}, "power")
	addWeather(&c, weather.Hour{PrecipitationMM: &trace}, "power")
	addWeather(&c, weather.Hour{TemperatureC: &temp, PrecipitationMM: &rain}, "power")
	addWeather(&c, weather.Hour{TemperatureC: &temp, PrecipitationMM: &dry}, "power")
	if c.Metrics["precipitation_hundredths_mm"] != 127 || c.Metrics["complete_hours"] != 2 || c.Metrics["zero_precipitation_hours"] != 1 || c.Metrics["positive_precipitation_hours"] != 2 {
		t.Fatal(c)
	}
	if _, ok := c.Metrics["precipitation_tenths_mm"]; ok {
		t.Fatal(c)
	}
	r := run{sources: []source{{kind: "power"}, {kind: "air"}, {kind: "xema"}, {kind: "xema-stations"}}}
	row := Row{Cells: []*Cell{&c, {}, {}, nil}}
	if r.completeWeather(row) {
		t.Fatal("model filled a gap in XEMA")
	}
	addWeather(row.Cells[2], weather.Hour{TemperatureC: &temp, PrecipitationMM: &dry}, "xema")
	if !r.completeWeather(row) {
		t.Fatal("complete weather was excluded")
	}
	row.Cells[0] = &Cell{}
	if r.completeWeather(row) {
		t.Fatal("XEMA filled a gap in the model")
	}
}
