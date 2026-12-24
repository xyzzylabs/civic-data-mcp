// Package portaljoin profiles verified portal query results and joins their
// captured rows. It never uses fields absent from a requested projection.
package portaljoin

import (
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type Row = map[string]any
type Field = portals.Field

// Candidates are suggestions. ExplicitOnly blocks implicit selection, e.g.
// a modification timestamp, or geometry without a trusted CRS.
type Candidate struct {
	Kind         string   `json:"kind"`
	Fields       []string `json:"fields"`
	CRS          string   `json:"crs,omitempty"`
	ExplicitOnly bool     `json:"explicit_only,omitempty"`
	Note         string   `json:"note,omitempty"`
	Valid        int      `json:"valid_rows"`
	Missing      int      `json:"missing_rows"`
	Invalid      int      `json:"invalid_rows"`
	Unresolved   int      `json:"unresolved_rows,omitempty"`
}
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// At contains local calendar labels in the analysis zone. Hour precision
// requires a real instant with a resolved UTC offset. Coarser values are
// calendar labels and must never be treated as instants.
type Stamp struct {
	At    time.Time
	Grain string // year, semester, quarter, month, day or hour
}
