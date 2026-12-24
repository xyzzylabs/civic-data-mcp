package portalcatalog

import (
	"encoding/json"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Column separates the published type from the observed JSON types. A numeric
// code in a string remains a string, preserving distinctions such as leading zeros.
// Absent keys, nulls and blank strings contribute only to Missing.
type Column struct {
	Name          string         `json:"name"`
	DeclaredType  string         `json:"declared_type,omitempty"`
	ObservedTypes map[string]int `json:"observed_types"`
	Missing       int            `json:"missing_rows"`
}

// Fields reports all candidates and the number of rows where each
// combination of automatically selected axes is usable together.
// AllRows counts the intersection of space, time and municipality.
type Fields struct {
	Columns               []Column        `json:"columns"`
	Space                 portaljoin.Axis `json:"space"`
	Time                  portaljoin.Axis `json:"time"`
	Municipality          portaljoin.Axis `json:"municipality"`
	Grain                 string          `json:"grain,omitempty"`
	SpaceTimeRows         int             `json:"space_time_rows"`
	MunicipalityTimeRows  int             `json:"municipality_time_rows"`
	SpaceMunicipalityRows int             `json:"space_municipality_rows"`
	AllRows               int             `json:"all_rows"`
}

// Profile summarizes one bounded result. Counts refer to sample rows only.
// It retains no example values, query filters or row-level data.
func Profile(page portals.Result) (Fields, error) {
	p, err := portaljoin.ProfileSample(page)
	if err != nil {
		return Fields{}, err
	}
	out := Fields{
		Columns:               make([]Column, len(p.Fields)),
		Space:                 p.Space,
		Time:                  p.Time,
		Municipality:          p.Municipality,
		SpaceTimeRows:         p.SpaceTimeRows,
		MunicipalityTimeRows:  p.MunicipalityTimeRows,
		SpaceMunicipalityRows: p.SpaceMunicipalityRows,
		AllRows:               p.AllRows,
	}
	// The join engine chooses the finest grain shared by valid labels.
	// Ambiguous clocks and fields requiring confirmation remain unselected.
	if p.Time.Selected != nil {
		out.Grain = p.Time.Selected.Kind
	}
	for i, f := range p.Fields {
		c := Column{Name: f.Name, DeclaredType: f.Type, ObservedTypes: map[string]int{}}
		for _, row := range page.Rows {
			if kind := observedType(row[f.Name]); kind == "" {
				c.Missing++
			} else {
				c.ObservedTypes[kind]++
			}
		}
		out.Columns[i] = c
	}
	return out, nil
}

func observedType(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		if strings.TrimSpace(v) == "" {
			return ""
		}
		return "string"
	case bool:
		return "boolean"
	case json.Number, float64, int, int64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "unknown"
	}
}
