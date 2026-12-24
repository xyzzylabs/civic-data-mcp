package portaljoin

import "github.com/xyzzylabs/civic-data-mcp/internal/portals"

// Sample contains inference results for a query page in memory. It deliberately
// carries no capture ID or digest. Only Profile verifies persisted input.
type Sample struct {
	Fields                    []Field
	Space, Time, Municipality Axis
	SpaceTimeRows             int
	MunicipalityTimeRows      int
	SpaceMunicipalityRows     int
	AllRows                   int
}

// ProfileSample runs the same selectors as a single-page profile and join
// without writing a publisher response to disk.
func ProfileSample(page portals.Result) (Sample, error) {
	if len(page.Datasets) != 1 {
		return Sample{}, invalid("expected one dataset per page")
	}
	loc, err := zone("")
	if err != nil {
		return Sample{}, err
	}
	t := table{
		scope:  Scope{Portal: page.Portal, DatasetID: page.Datasets[0].ID, IdescatSelection: page.IdescatSelection},
		fields: outputFields(page),
		rows:   page.Rows,
	}
	if len(t.fields) > 1024 {
		return Sample{}, fail("budget_exceeded", "project fewer columns before profiling")
	}
	s := Sample{
		Fields:       t.fields,
		Space:        spatialAxis(t),
		Time:         temporalAxis(t, loc),
		Municipality: municipalityAxis(t),
	}

	// Rows qualifying for two separate axes need not qualify for both.
	// Avoid parsing potentially large polygons twice on complete columns.
	for _, row := range t.rows {
		if t.scope.missingCell(row) {
			continue
		}
		var spatial, temporal, municipal bool
		if c := s.Time.Selected; c != nil {
			_, why := t.scope.stamp(row, *c, loc)
			temporal = why == ""
		}
		if c := s.Municipality.Selected; c != nil {
			_, why := parseMunicipality(row, *c)
			municipal = why == ""
		}
		if c := s.Space.Selected; c != nil && (temporal || municipal) {
			if c.Valid == len(t.rows) {
				spatial = true
			} else if isArea(c) {
				_, why := parseArea(row, *c)
				spatial = why == ""
			} else {
				_, why := parseSpace(row, *c)
				spatial = why == ""
			}
		}
		if temporal && spatial {
			s.SpaceTimeRows++
		}
		if temporal && municipal {
			s.MunicipalityTimeRows++
		}
		if spatial && municipal {
			s.SpaceMunicipalityRows++
		}
		if spatial && temporal && municipal {
			s.AllRows++
		}
	}
	return s, nil
}
