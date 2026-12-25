// Package places resolves local place names and exports verified spatial
// inventories. A reference location alone never establishes an observation.
package places

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Request struct {
	Year        string   `json:"year,omitempty" jsonschema:"Restrict named point tables to an edition year YYYY. For schools use the starting calendar year."`
	City        string   `json:"city,omitempty" jsonschema:"Installed city slug for local named points. Omit for Barcelona municipal references or explicitly pinned snapshots."`
	Query       string   `json:"query" jsonschema:"Point label or Barcelona street, building address, attraction or district name"`
	SnapshotIDs []string `json:"snapshot_ids,omitempty" jsonschema:"Restrict to one snapshot per reference. Use both street and address files for full street names."`
	Limit       int      `json:"limit,omitempty" jsonschema:"Maximum candidates 1 to 20, default 5"`
}

type Result struct {
	Year        string      `json:"year,omitempty"`
	City        string      `json:"city"`
	Query       string      `json:"query"`
	Status      string      `json:"status" jsonschema:"resolved, ambiguous or not_found. Partial matches always require clarification."`
	Total       int         `json:"total"`
	Candidates  []Candidate `json:"candidates"`
	SnapshotIDs []string    `json:"snapshot_ids"`
	Synthetic   bool        `json:"synthetic"`
	Missing     []string    `json:"missing_references,omitempty"`
}

type Candidate struct {
	Edition          string  `json:"edition_year,omitempty"`
	SnapshotID       string  `json:"snapshot_id"`
	StreetSnapshotID string  `json:"street_snapshot_id,omitempty"`
	Kind             string  `json:"kind"`
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	District         string  `json:"district,omitempty"`
	Lat              float64 `json:"lat,omitempty"`
	Lon              float64 `json:"lon,omitempty"`
	Match            string  `json:"match"`
	Accuracy         string  `json:"accuracy"`
	AccessDate       string  `json:"access_date"`
	Validity         string  `json:"validity"`
}

type MapRequest struct {
	SnapshotID         string  `json:"snapshot_id"`
	At                 string  `json:"at,omitempty" jsonschema:"RFC3339 instant required for Bicing information and noise equipment"`
	Lat                float64 `json:"lat,omitempty"`
	Lon                float64 `json:"lon,omitempty"`
	Radius             float64 `json:"radius_m,omitempty" jsonschema:"Inclusive search circle, 1 to 10000 metres"`
	District           string  `json:"district,omitempty" jsonschema:"Two-digit code, mutually exclusive with a circle"`
	DistrictSnapshotID string  `json:"district_snapshot_id,omitempty" jsonschema:"District boundary snapshot when filtering another layer by district"`
	Limit              int     `json:"limit,omitempty" jsonschema:"Maximum 1 to 100 features, default 20. Geometry size may shorten pages."`
	Cursor             string  `json:"cursor,omitempty"`
}

type Collection struct {
	Edition            string    `json:"edition_year,omitempty"`
	City               string    `json:"city"`
	Type               string    `json:"type"`
	Features           []Feature `json:"features"`
	SnapshotID         string    `json:"snapshot_id"`
	DistrictSnapshotID string    `json:"district_snapshot_id,omitempty"`
	Synthetic          bool      `json:"synthetic"`
	At                 string    `json:"at,omitempty"`
	Kind               string    `json:"kind"`
	Total              int       `json:"total"`
	Unlocated          int       `json:"unlocated"`
	Matched            int       `json:"matched"`
	Next               string    `json:"next_cursor,omitempty"`
}

type Feature struct {
	Type       string     `json:"type"`
	ID         string     `json:"id"`
	Geometry   Geometry   `json:"geometry"`
	Properties Properties `json:"properties"`
}

type Geometry struct {
	Type        string `json:"type"`
	Coordinates any    `json:"coordinates"`
}

type Properties struct {
	SnapshotID string `json:"snapshot_id"`
	Key        string `json:"key,omitempty"`
	Name       string `json:"name,omitempty"`
	ObservedAt string `json:"observed_at,omitempty"`
	Boundary   bool   `json:"boundary_date,omitempty"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }
func invalid(message string) error    { return fail("invalid_request", message) }
