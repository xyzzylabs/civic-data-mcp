package layers

import (
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Capability describes the same alignment used at execution. A blank
// grain with a non-empty kind denotes a static reference.
func Capability(m snapshot.Manifest) (kind, grain string) { return capability(m) }

// ValidatePlan applies the engine's request and budget rules without
// opening any observation rows or implying verified source coverage.
func ValidatePlan(q Request) error {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return fail("timezone_unavailable", "Europe/Madrid unavailable")
	}
	r := run{q: q, loc: loc}
	return r.validate()
}

// ValidatePowerScope enforces identical model and geometry rules in the
// planner and the execution engine. kinds includes resolved dependencies.
func ValidatePowerScope(q Request, kinds []string) error {
	if !slices.Contains(kinds, "power") {
		return nil
	}
	if q.Grain == "snapshot" {
		return incompatible("NASA POWER is a temporal model and has no spatial inventory")
	}
	spatial := q.Radius != 0 || q.PairRadius != 0 || q.District != ""
	if !spatial {
		return nil
	}
	if !q.Context {
		return incompatible("NASA POWER cannot be located within the requested area. Set include_context for time-only model data")
	}
	for _, k := range kinds {
		if pointKind(k) {
			return nil
		}
		switch k {
		case "road-map", "gauge-sites", "stations", "agenda", "culture", "auditoriums":
			return nil
		case "noise":
			if slices.Contains(kinds, "equipment") {
				return nil
			}
		case "bicing":
			if slices.Contains(kinds, "positions") {
				return nil
			}
		case "incidents":
			if q.District != "" {
				return nil
			}
		case "districts":
			if q.Radius != 0 {
				return nil
			}
		}
	}
	return incompatible("spatial requests with NASA POWER need an additional layer with usable geometry")
}
