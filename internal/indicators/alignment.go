package indicators

import (
	"cmp"
	"slices"
)

// UnitMatch describes source units. A reviewed adapter may convert units
// before aggregation, e.g. integrating a rate over its documented interval.
type UnitMatch struct {
	Status    string `json:"status"`
	Left      string `json:"left,omitempty"`
	Right     string `json:"right,omitempty"`
	Canonical string `json:"canonical,omitempty"`
	Scale     string `json:"right_to_left_scale,omitempty"`
	Offset    string `json:"right_to_left_offset,omitempty"`
}

func compareUnits(a, b string) UnitMatch {
	u := UnitMatch{Left: a, Right: b}
	u.Status, u.Canonical, u.Scale, u.Offset = unitAlignment(a, b)
	return u
}

type MeasureMatch struct {
	Documentation *DocComparison `json:"column_documentation,omitempty"`
	ID            string         `json:"id"`
	LeftField     string         `json:"left_field,omitempty"`
	RightField    string         `json:"right_field,omitempty"`
	LeftCount     int            `json:"left_fields"`
	RightCount    int            `json:"right_fields"`
	Units         UnitMatch      `json:"units"`
	Method        MethodMatch    `json:"method"`
	Level         string         `json:"territory_level"`
}
type AlignmentCounts struct {
	Pairs       int            `json:"pairs_with_measurements"`
	Matches     int            `json:"matched_ids"`
	Units       map[string]int `json:"units,omitempty"`
	Methods     map[string]int `json:"methods,omitempty"`
	Levels      map[string]int `json:"territory_levels,omitempty"`
	Territories map[string]int `json:"territories,omitempty"`
}
type measureHint struct {
	measure          Measure
	count            int
	operation, scope string
}

func measurementIndex(s SemanticSource) map[string]measureHint {
	var index map[string]measureHint
	for _, m := range s.Measures {
		if m.Role != "measurement" || m.ID == "statistical_cell" && m.Basis == "adapter" || m.ID == "" || m.ID == "unknown" {
			continue
		}
		if index == nil {
			index = map[string]measureHint{}
		}
		h := index[m.ID]
		if h.count == 0 {
			h.measure = m
			h.operation = operationHint(m.Field)
			h.scope = scopeHint(s.Title, m.ID)
		}
		h.count++
		index[m.ID] = h
	}
	return index
}

func reviewedMatch(a, b Definition) MeasureMatch {
	m := MeasureMatch{ID: a.Indicator, LeftField: a.SourceField, RightField: b.SourceField, LeftCount: 1, RightCount: 1,
		Units: compareUnits(a.SourceUnit, b.SourceUnit), Method: reviewedMethods(a, b), Level: "unknown"}
	if a.TerritoryLevel != "" && b.TerritoryLevel != "" {
		m.Level = "different"
		if territoryLevel(a.TerritoryLevel) == territoryLevel(b.TerritoryLevel) {
			m.Level = "same"
		}
	}
	// Hourly POWER rates have a documented one-hour integration in the
	// adapter. This is not a generic unit conversion of mm/h into mm.
	if m.Units.Status == "incompatible" && a.Unit != "" && a.Unit == b.Unit && a.Origin == "pack" && b.Origin == "pack" && !a.Descriptive && !b.Descriptive {
		m.Units.Status = "adapter_normalized"
		m.Units.Canonical = a.Unit
	}
	return m
}

// These columns identify a potential key. They do not establish that the
// measurements are aggregated at that level, or which territories occur.
func territoryHint(s SemanticSource) string {
	hint := ""
	for _, m := range s.Measures {
		if m.Role != "dimension" && m.Role != "identifier" {
			continue
		}
		f := territoryColumn(s.Portal, m.Field)
		if f.level == "municipality" {
			return f.level
		}
		if f.level == "comarca" || hint == "" {
			hint = f.level
		}
	}
	return hint
}
func alignment(id string, a, b marker) MeasureMatch {
	level := "unknown"
	if a.level != "" && b.level != "" {
		level = "different_key_levels"
		if a.level == b.level {
			level = "same_key_level"
		}
	}
	x, y := a.measured[id], b.measured[id]
	if x.count != 1 || y.count != 1 {
		method := MethodMatch{Status: "ambiguous", LeftScope: x.scope, RightScope: y.scope}
		if x.scope != "" && y.scope != "" && x.scope != y.scope {
			method.Status = "conflicting_hints"
			method.Reasons = []string{"subject_hint_differs"}
		}
		return MeasureMatch{ID: id, LeftCount: x.count, RightCount: y.count, Units: UnitMatch{Status: "ambiguous"}, Method: method, Level: level}
	}
	left, lok := a.contracts[id]
	right, rok := b.contracts[id]
	if lok && rok {
		return reviewedMatch(left, right)
	}
	return MeasureMatch{Documentation: columnDocs(a.doc, b.doc, x.measure.Field, y.measure.Field), ID: id, LeftField: x.measure.Field, RightField: y.measure.Field, LeftCount: 1, RightCount: 1, Units: compareUnits(x.measure.Unit, y.measure.Unit), Method: compareMethodHints(x, y), Level: level}
}

// Only count one alignment per shared ID. Repeated fields are ambiguous,
// so there is never a Cartesian product of columns across the two sources.
func commonMeasurements(a, b marker, filter string, visit func(string) bool) {
	x, y := a.measured, b.measured
	if len(y) < len(x) {
		x, y = y, x
	}
	if filter != "" {
		if x[filter].count > 0 && y[filter].count > 0 {
			visit(filter)
		}
		return
	}
	for id := range x {
		if y[id].count > 0 && !visit(id) {
			return
		}
	}
}
func sharedMeasurement(a, b marker, filter string) bool {
	found := false
	commonMeasurements(a, b, filter, func(string) bool { found = true; return false })
	return found
}

func matchFields(a, b marker, filter string) []MeasureMatch {
	var out []MeasureMatch
	commonMeasurements(a, b, filter, func(id string) bool {
		out = append(out, alignment(id, a, b))
		return true
	})
	slices.SortFunc(out, func(a, b MeasureMatch) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func increment(counts *map[string]int, status string) {
	if *counts == nil {
		*counts = map[string]int{}
	}
	(*counts)[status]++
}
func (c *AlignmentCounts) count(a, b marker, filter string) error {
	n := 0
	excess := false
	commonMeasurements(a, b, filter, func(id string) bool {
		n++
		if n > 128 || c.Matches >= 1000000 {
			excess = true
			return false
		}
		v := alignment(id, a, b)
		increment(&c.Units, v.Units.Status)
		increment(&c.Methods, v.Method.Status)
		increment(&c.Levels, v.Level)
		c.Matches++
		return true
	})
	if excess {
		return fail("budget_exceeded", "narrow the selection or specify measurement")
	}
	if n > 0 {
		c.Pairs++
	}
	return nil
}
