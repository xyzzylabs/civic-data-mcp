package planner

import (
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
)

// Resolve city-specific references only after selecting the editions. Native
// Barcelona dependencies and generic pack columns have no municipal semantics.
func (p *PlanResult) planCity(root string, q PlanRequest, ids []string, local []snapshot.Snapshot, pins map[string]string) error {
	if q.Clock != "" || q.District != "" {
		p.block("pack_scope", "datasets", "Remove road_clock and Barcelona district codes for this city pack.")
		return nil
	}
	p.selectSources(q, ids, local, pins)
	if len(p.Issues) > 0 {
		return nil
	}
	if q.Context && !slices.ContainsFunc(p.Sources, func(s PlanSource) bool { return s.Kind == "power" }) {
		p.block("pack_scope", "include_context", "Time-only context in municipal profiles requires NASA POWER.")
		return nil
	}
	points := p.Sources
	if q.Place != "" && q.Month != "" && slices.ContainsFunc(p.Sources, func(s PlanSource) bool { return s.Kind == "air" || s.Kind == "xema" }) {
		// A school or XEMA directory may supply the requested centre even
		// when the user named only the observation layers. Resolve across
		// the compatible editions, then keep the exact matched reference.
		start, _, _ := snapshot.Month(q.Month, planZone)
		points = slices.Clone(points)
		for _, snap := range local {
			m := snap.Source
			if m.Profile == nil || m.Profile.City != q.City || slices.ContainsFunc(p.Sources, func(s PlanSource) bool { return s.DatasetID == m.DatasetID }) {
				continue
			}
			kind, _ := fusion.Capability(m)
			if kind == "xema-stations" || kind == "schools" && m.Profile.Edition == fusion.SchoolEdition(start) {
				points = append(points, PlanSource{SnapshotID: snap.ID, DatasetID: m.DatasetID, Points: true})
			}
		}
	}
	if err := p.area(root, &q, pins, points); err != nil || len(p.Issues) > 0 {
		return err
	}
	// A resolved Barcelona district can supply an area even if the request
	// omitted district. Never discard it by routing to citywide coverage.
	if q.District != "" {
		p.block("geometry_required", "datasets", "Add a native Barcelona layer with geometry for a district query.")
		return nil
	}
	if p.Place != nil {
		for _, point := range points[len(p.Sources):] {
			if point.SnapshotID != p.Place.Candidates[0].SnapshotID {
				continue
			}
			pins[point.DatasetID] = point.SnapshotID
			p.Sources = nil
			p.selectSources(q, append(slices.Clone(ids), point.DatasetID), local, pins)
			if len(p.Issues) > 0 {
				return nil
			}
			p.note("The named location adds its matching local directory to the join.")
			break
		}
	}
	src := p.Sources[0]
	if p.Place != nil && p.Place.Synthetic != src.Synthetic {
		p.block("mixed_sources", "place", "Use a place from the same source type as the observations.")
		return nil
	}
	// Keep the simple page, single-table map and all-station coverage tools
	// when the caller has not requested alignment or a station selection.
	join := len(p.Sources) > 1 || q.PairRadius != 0 || q.Station != ""
	switch src.Kind {
	case "air":
		join = join || q.Radius != 0 || q.Grain != ""
	case "xema", "power":
		join = join || q.Radius != 0 || q.Grain != "" && q.Grain != "hour"
	}
	if !join {
		p.planProfile(q, src)
		return nil
	}
	p.municipalJoin(q)
	return nil
}

func (p *PlanResult) municipalJoin(q PlanRequest) {
	var schools, air, weather bool
	points := 0
	for _, s := range p.Sources {
		switch s.Kind {
		case "schools":
			schools = true
			points++
			p.note("School locations use directory edition " + s.Edition + ". They do not measure activity or attendance.")
			if q.Month != "" {
				p.note("The month selects a school directory by a September to August convention for spatial context only.")
			}
		case "air":
			air = true
			points++
		case "xema-stations":
			points++
			p.note("Directory status cannot establish historical station availability.")
		case "xema", "power":
			weather = true
		default:
			p.block("pack_scope", "datasets", "Choose reviewed municipal sources for a join. Use generic pack tables individually.")
			return
		}
	}
	area := q.Radius != 0 || q.PairRadius != 0
	if q.Radius != 0 && !fusion.RegionalPoint(q.Lat, q.Lon) {
		p.block("invalid_circle", "radius_m", "Use a WGS84 centre in the supported Catalonia area.")
	}
	if q.PairRadius != 0 && (q.PairRadius < 1 || q.PairRadius > 10000 || points < 2) {
		p.block("invalid_pairs", "pair_radius_m", "Use a distance from 1 to 10000 metres with at least two of schools, air sites and XEMA stations.")
	}
	if q.Grain == "" {
		switch {
		case !weather && (!air || q.Month == "" && area):
			q.Grain = "snapshot"
		case air:
			q.Grain = "day"
		}
	}
	if q.Grain == "snapshot" {
		// Calendar arguments select input editions here. The inventory
		// itself cannot supply temporal coverage.
		if schools || air {
			q.Month, q.Year = "", ""
		}
	} else {
		if schools && !area {
			p.block("area_required", "radius_m", "Supply a circle or pair_radius_m for spatial school context.")
		}
		if air {
			if q.Grain == "hour" {
				p.block("unsupported_grain", "grain", "Use calendar days or months for municipal air quality.", "day", "month")
			}
			p.note("Air data use calendar dates. Individual air slots have no verified alignment to weather hours.")
		}
	}
	if len(p.Issues) == 0 {
		p.executable(q)
	}
}
