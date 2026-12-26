package indicators

import (
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
)

var structureGrains = []string{"hour", "day", "month", "quarter", "semester", "year"}

var structureChoices = []string{
	"all", "temporal", "timestamp", "time_series", "multidimensional",
	"geographic", "geometry", "polygon", "spatiotemporal", "space_time", "municipality_time",
	"jsonstat", "arcgis", "csv", "unprofiled",
}

// StructureProfile reuses the saved field parser's decisions and caveats.
// A candidate with an ambiguous clock or an unknown CRS stays a candidate.
type StructureProfile struct {
	Mode                 string           `json:"mode,omitempty"`
	Rows                 int              `json:"sample_rows"`
	More                 bool             `json:"more"`
	Features             []string         `json:"features"`
	Time                 *portaljoin.Axis `json:"time,omitempty"`
	Space                *portaljoin.Axis `json:"space,omitempty"`
	Municipality         *portaljoin.Axis `json:"municipality,omitempty"`
	SpaceTimeRows        int              `json:"space_time_rows"`
	MunicipalityTimeRows int              `json:"municipality_time_rows"`
	Dimensions           []string         `json:"dimension_fields,omitempty"`
	Geography            []string         `json:"territory_fields,omitempty"`
	Geometry             []string         `json:"geometry_fields,omitempty"`
	Values               []string         `json:"value_candidates,omitempty"`
}

type StructureInventory struct {
	Profiled      int            `json:"profiled"`
	ByFeature     map[string]int `json:"by_feature"`
	ByMode        map[string]int `json:"by_mode"`
	ByGrain       map[string]int `json:"by_grain"`
	ByTimeStatus  map[string]int `json:"by_time_status"`
	BySpaceStatus map[string]int `json:"by_space_status"`
}

func automaticAxis(a portaljoin.Axis) bool {
	return a.Status == "automatic" && a.Selected != nil && !a.Selected.ExplicitOnly && a.Selected.Valid > 0
}

func axisFields(a portaljoin.Axis) map[string]bool {
	names := map[string]bool{}
	for _, c := range a.Candidates {
		for _, name := range c.Fields {
			names[name] = true
		}
	}
	return names
}

func territoryDimension(id string) string {
	switch id {
	case "municipality", "municipality_code", "district", "district_code", "neighbourhood", "neighbourhood_code", "county", "province", "region", "territory", "census_section", "postal_code":
		return strings.TrimSuffix(id, "_code")
	}
	return ""
}

func profileStructure(s *SemanticSource) StructureProfile {
	o := StructureProfile{Mode: sampleMode(s), Features: []string{}}
	e := s.indexed
	if e == nil || s.Availability != "sampled" || e.Profile == nil || e.Rows <= 0 || s.CaptureID == "" {
		o.Features = []string{"unprofiled"}
		return o
	}
	p := e.Profile
	o.Rows, o.More = e.Rows, e.More
	o.Time, o.Space, o.Municipality = &p.Time, &p.Space, &p.Municipality
	o.SpaceTimeRows, o.MunicipalityTimeRows = p.SpaceTimeRows, p.MunicipalityTimeRows
	switch o.Mode {
	case "jsonstat_cells":
		o.Features = append(o.Features, "jsonstat")
	case "arcgis_geojson", "diba_arcgis":
		o.Features = append(o.Features, "arcgis")
	case "csv", "sepe_csv":
		o.Features = append(o.Features, "csv")
	}

	timeFields := axisFields(p.Time)
	spaceFields := axisFields(p.Space)
	townFields := axisFields(p.Municipality)
	dimensions := map[string]bool{}
	for _, c := range p.Columns {
		if c.Missing >= o.Rows {
			continue
		}
		m := fieldSemantic(c.Name, c.DeclaredType)
		area := territoryDimension(m.ID)
		if townFields[c.Name] {
			area = "municipality"
		}
		// Category codes identify the axes of a JSON-stat cell. HOUR
		// can be a survey response, distinct from the cube time axis.
		category := o.Mode == "jsonstat_cells" && c.DeclaredType == "category"
		switch {
		case timeFields[c.Name]:
			continue
		case spaceFields[c.Name] || m.Role == "geometry" && m.ID == "geometry":
			o.Geometry = append(o.Geometry, c.Name)
		case area != "":
			o.Geography = append(o.Geography, c.Name)
			o.Dimensions = append(o.Dimensions, c.Name)
			// A district name and its district code are one axis.
			dimensions[area] = true
		case category, m.ID == "station_code", m.ID == "organisation_code", m.Role == "dimension" && m.ID != "unit", m.Role == "category" && m.ID != "status":
			o.Dimensions = append(o.Dimensions, c.Name)
			dimensions["field:"+c.Name] = true
		case m.Role == "measurement" || m.ID == "amount" || m.ID == "total" || m.ID == "value":
			// Text may encode publisher-specific numbers or suppression.
			// These are hints only. Never infer units or coerce strings.
			if c.ObservedTypes["number"] > 0 || c.ObservedTypes["string"] > 0 {
				o.Values = append(o.Values, c.Name)
			}
		}
	}
	for _, names := range [][]string{o.Geometry, o.Geography, o.Dimensions, o.Values} {
		slices.Sort(names)
	}
	if slices.ContainsFunc(p.Time.Candidates, func(c portaljoin.Candidate) bool { return c.Valid > 0 || c.Unresolved > 0 }) {
		o.Features = append(o.Features, "temporal")
	}
	if slices.ContainsFunc(p.Time.Candidates, func(c portaljoin.Candidate) bool { return c.Kind == "hour" && (c.Valid > 0 || c.Unresolved > 0) }) {
		o.Features = append(o.Features, "timestamp")
	}
	if automaticAxis(p.Time) {
		dimensions["period"] = true
		if len(o.Values) > 0 {
			o.Features = append(o.Features, "time_series")
		}
		space := automaticAxis(p.Space) && o.SpaceTimeRows > 0
		town := automaticAxis(p.Municipality) && o.MunicipalityTimeRows > 0
		if space {
			o.Features = append(o.Features, "space_time")
		}
		if town {
			o.Features = append(o.Features, "municipality_time")
		}
		if space || town {
			o.Features = append(o.Features, "spatiotemporal")
		}
	}
	if len(dimensions) >= 2 && len(o.Values) > 0 {
		o.Features = append(o.Features, "multidimensional")
	}
	if len(o.Geometry) > 0 || len(o.Geography) > 0 {
		o.Features = append(o.Features, "geographic")
	}
	if len(o.Geometry) > 0 {
		o.Features = append(o.Features, "geometry")
	}
	if slices.ContainsFunc(p.Space.Candidates, func(c portaljoin.Candidate) bool {
		return (c.Kind == "polygon" || c.Kind == "wkt_polygon") && (c.Valid > 0 || c.Unresolved > 0)
	}) {
		o.Features = append(o.Features, "polygon")
	}
	slices.Sort(o.Features)
	return o
}

func structureInventory(rows []SemanticSource) *StructureInventory {
	out := &StructureInventory{ByFeature: map[string]int{}, ByMode: map[string]int{}, ByGrain: map[string]int{}, ByTimeStatus: map[string]int{}, BySpaceStatus: map[string]int{}}
	for i := range rows {
		s := profileStructure(&rows[i])
		rows[i].Structure = &s
		for _, feature := range s.Features {
			out.ByFeature[feature]++
		}
		if s.Time == nil {
			continue
		}
		out.Profiled++
		out.ByMode[s.Mode]++
		out.BySpaceStatus[s.Space.Status]++
		out.ByTimeStatus[s.Time.Status]++
		if automaticAxis(*s.Time) {
			out.ByGrain[s.Time.Selected.Kind]++
		}
	}
	return out
}
