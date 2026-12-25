package noise

import (
	"math"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// EnergyProfile preserves numeric coverage and extrema even for hours that
// cannot supply an equivalent level.
var EnergyProfile = snapshot.Adapter{Zone: Zone, Read: Profile.Read, Describe: func(p snapshot.Pin, start time.Time) (Manifest, error) {
	m, err := describe(p, start)
	if err != nil {
		return m, err
	}
	m.Transform = snapshot.EnergyTransform
	m.IndexSchema = "Elapsed hours with reporting IDs, row counts, minute ranges and per-monitor LAeq for exactly one finite row in every UTC minute. Any extra, missing or invalid keyed row excludes that monitor-hour from LAeq."
	m.Measurement = "Hourly LAeq from equal-duration linear energy means of 60 one-minute levels (dB inferred). Scale and calibration unverified."
	return m, nil
}}

// EquivalentDB combines finite, equal-duration levels in the energy domain.
// The maximum sets a reference that keeps each exponential in [0,1] and
// guarantees a nonzero total. The empty mean is undefined.
func EquivalentDB(levels []float64) float64 {
	if len(levels) == 0 {
		return math.NaN()
	}
	peak := slices.Max(levels)
	var sum float64
	for _, v := range levels {
		sum += math.Pow(10, (v-peak)/10)
	}
	return peak + 10*math.Log10(sum/float64(len(levels)))
}

type minutes struct {
	present uint64
	level   [60]float64
}

// Entries are absent until the first keyed row. A nil entry closes a series
// as soon as it is complete or disqualified, releasing the minute buffer.
type energyHour map[string]*minutes

func (e energyHour) add(h *Hour, id string, minute int, value float64, valid bool) {
	s, seen := e[id]
	if !valid || seen && s == nil {
		// An extra row can arrive after a complete hour was emitted.
		delete(h.LAeq, id)
		if len(h.LAeq) == 0 {
			h.LAeq = nil
		}
		e[id] = nil
		return
	}
	if !seen {
		s = new(minutes)
		e[id] = s
	}
	bit := uint64(1) << minute
	if s.present&bit != 0 {
		e[id] = nil
		return
	}
	s.present |= bit
	s.level[minute] = value
	if s.present == (1<<60)-1 {
		if h.LAeq == nil {
			h.LAeq = make(map[string]float64)
		}
		// Sum in UTC minute order even if the source is unsorted.
		h.LAeq[id] = EquivalentDB(s.level[:])
		e[id] = nil
	}
}
