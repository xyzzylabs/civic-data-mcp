package weather

import (
	"encoding/json"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Coverage counts intervals per variable. XEMA requires two validated SH slots.
// The port publishes six 10-minute slots with no row-level validation flag.
type Coverage struct {
	UsableUnflagged int `json:"usable_unflagged,omitempty"`
	Valid           int `json:"valid"`
	Absent          int `json:"absent"`
	MissingFlag     int `json:"missing_flag"`
	RejectedFlag    int `json:"rejected_flag"`
	MissingValue    int `json:"missing_value"`
	InvalidValue    int `json:"invalid_value"`
}

type Hour struct {
	TemperatureC          *float64 `json:"temperature_c"`
	PrecipitationMM       *float64 `json:"precipitation_mm"`
	TemperatureCoverage   Coverage `json:"temperature_coverage"`
	PrecipitationCoverage Coverage `json:"precipitation_coverage"`
}

const (
	absent = iota
	missingFlag
	rejectedFlag
	missingValue
	invalidValue
	valid
)

type slot struct {
	State  int   `json:"state"`
	Tenths int32 `json:"tenths,omitempty"`
}

type pair [2]slot

type readings struct {
	Temperature   pair `json:"32"`
	Precipitation pair `json:"35"`
}

type Index struct {
	Stations map[string][]readings `json:"stations"`
	start    time.Time
}

// At selects the elapsed hour containing t. Repeated local clock hours
// remain distinct across the autumn daylight saving transition.
func (idx *Index) At(station string, t time.Time) Hour {
	var r readings
	if values := idx.Stations[station]; !t.Before(idx.start) {
		i := int(t.Sub(idx.start) / time.Hour)
		if i < len(values) {
			r = values[i]
		}
	}
	var h Hour
	h.TemperatureC, h.TemperatureCoverage = r.Temperature.measure(20)        // two equal duration means, in tenths
	h.PrecipitationMM, h.PrecipitationCoverage = r.Precipitation.measure(10) // sum of two totals, in tenths
	return h
}

func (p pair) measure(divisor float64) (*float64, Coverage) {
	var c Coverage
	for _, s := range p {
		switch s.State {
		case absent:
			c.Absent++
		case missingFlag:
			c.MissingFlag++
		case rejectedFlag:
			c.RejectedFlag++
		case missingValue:
			c.MissingValue++
		case invalidValue:
			c.InvalidValue++
		case valid:
			c.Valid++
		}
	}
	if c.Valid != 2 {
		return nil, c
	}
	v := (float64(p[0].Tenths) + float64(p[1].Tenths)) / divisor
	return &v, c
}

func Decode(m snapshot.Manifest, b []byte) (*Index, error) {
	if m.Transform != Version || m.Timezone != Adapter.Zone {
		return nil, fail("unsupported_edition", "expected a Barcelona XEMA weather snapshot")
	}
	start, end, err := snapshot.Month(m.DeclaredMonth, m.Timezone)
	if err != nil {
		return nil, err
	}
	bad := fail("schema_changed", "invalid weather index")
	var idx Index
	if json.Unmarshal(b, &idx) != nil || len(idx.Stations) == 0 || len(idx.Stations) > 3 {
		return nil, bad
	}
	for id, values := range idx.Stations {
		if !stationAllowed(&m, id) || len(values) != int(end.Sub(start)/time.Hour) {
			return nil, bad
		}
		for _, r := range values {
			for j := range r.Temperature {
				temp, precip := r.Temperature[j], r.Precipitation[j]
				if temp.State < absent || temp.State > valid || precip.State < absent || precip.State > valid || precip.Tenths < 0 {
					return nil, bad
				}
			}
		}
	}
	idx.start = start
	return &idx, nil
}
