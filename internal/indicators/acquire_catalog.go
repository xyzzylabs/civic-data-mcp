package indicators

import (
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Schema eligibility only. The online planner must independently replay the
// parent capture and verify real columns, area, link, pagination and values.
type AcquisitionProfile struct {
	Status       string   `json:"status"`
	Mode         string   `json:"mode,omitempty"`
	Measurements []string `json:"measurements,omitempty"`
}
type AcquisitionInventory struct {
	ByStatus      map[string]int `json:"by_status"`
	ByPortal      map[string]int `json:"eligible_by_portal"`
	ByMeasurement map[string]int `json:"eligible_by_measurement"`
}

func profileFields(s *SemanticSource) []portals.Field {
	if s.indexed == nil || s.indexed.Profile == nil {
		return nil
	}
	cols := s.indexed.Profile.Columns
	fields := make([]portals.Field, len(cols))
	for i, c := range cols {
		fields[i] = portals.Field{Name: c.Name, Type: c.DeclaredType}
	}
	return fields
}

func profileAcquisition(s *SemanticSource) AcquisitionProfile {
	a := AcquisitionProfile{Status: "no_sample", Mode: sampleMode(s)}
	if s.Availability != "sampled" || s.indexed == nil || s.CaptureID == "" || s.indexed.Profile == nil {
		return a
	}
	switch a.Mode {
	case "socrata", "ckan_datastore", "ods_records":
	default:
		a.Status = "unsupported_route"
		return a
	}
	if s.PublisherField == "conflict" || s.Documentation != nil && s.Documentation.Status == "conflict" {
		a.Status = "conflicting_metadata"
		return a
	}
	a.Status = "no_safe_projection"
	fields := profileFields(s)
	for _, m := range s.Measures {
		if m.Role != "measurement" || !candidateTitle(s, m.ID) || slices.Contains(a.Measurements, m.ID) {
			continue
		}
		if _, why := acquisitionProjection(s, m.ID, fields); why == "" {
			a.Measurements = append(a.Measurements, m.ID)
		}
	}
	if len(a.Measurements) > 0 {
		slices.Sort(a.Measurements)
		a.Status = "eligible"
	}
	return a
}

func acquisitionInventory(rows []SemanticSource) *AcquisitionInventory {
	annotateAggregates(rows)
	out := &AcquisitionInventory{ByStatus: map[string]int{}, ByPortal: map[string]int{}, ByMeasurement: map[string]int{}}
	for i := range rows {
		a := profileAcquisition(&rows[i])
		rows[i].Acquisition = &a
		out.ByStatus[a.Status]++
		if a.Status == "eligible" {
			out.ByPortal[rows[i].Portal]++
		}
		for _, id := range a.Measurements {
			out.ByMeasurement[id]++
		}
	}
	return out
}
