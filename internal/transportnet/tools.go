// Package transportnet calculates scheduled station reachability from one
// verified GTFS edition. It performs no acquisition or realtime polling.
package transportnet

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func Tools() []module.Tool {
	return []module.Tool{
		contracts.Contextual("route_transit", "Find the earliest scheduled journey between stations in one local GTFS edition. Includes initial waiting, transfers and service dates. No realtime or fare data.", route, bounds),
		contracts.Contextual("transit_isochrone", "Find stations reachable within a time budget including initial waiting. Returns paginated GeoJSON points or idealized walking envelopes. No street graph.", isochrone, bounds),
		contracts.Contextual("analyze_accessibility", "Measure access to a supplied set of weighted WGS84 destinations by scheduled transit and one bounded straight-line walk. No street or step-free routing.", access, bounds),
	}
}

func bounds(_ string, s *jsonschema.Schema) {
	p := s.Properties
	p["schedule_id"].Pattern = "^[0-9a-f]{64}$"
	p["departure"].Pattern = "^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$"
	set := func(a *jsonschema.Schema, lo, hi float64) {
		if a != nil {
			a.Minimum, a.Maximum = &lo, &hi
		}
	}
	for _, k := range []string{"origin_stop_id", "destination_stop_id"} {
		if v := p[k]; v != nil {
			n := 1
			v.MinLength = &n
		}
	}
	p["max_transfers"].Type, p["max_transfers"].Types = "integer", nil
	set(p["max_transfers"], 0, 4)
	set(p["budget_minutes"], 1, 360)
	set(p["transfer_minutes"], 1, 60)
	set(p["max_walk_m"], 1, 3000)
	set(p["walk_m_per_minute"], 30, 120)
	set(p["offset"], 0, 100000)
	if g := p["geometry"]; g != nil {
		g.Enum = []any{"stations", "walk_catchments"}
	}
	if t := p["targets"]; t != nil {
		one, n := 1, 20
		t.Type, t.Types, t.MinItems, t.MaxItems = "array", nil, &one, &n
		a := t.Items.Properties
		maxID := 64
		a["id"].MinLength, a["id"].MaxLength = &one, &maxID
		set(a["lat"], -90, 90)
		set(a["lon"], -180, 180)
		set(a["weight"], 1, 1000000)
	}
}

type Query struct {
	ScheduleID string `json:"schedule_id" jsonschema:"One verified local edition from list_gtfs_schedules."`
	Departure  string `json:"departure" jsonschema:"RFC3339 departure instant with seconds and explicit offset or Z. Includes waiting from this instant."`
	OriginID   string `json:"origin_stop_id" jsonschema:"Exact GTFS stop ID. A platform selects its whole station. The rider starts ready to board."`
	Budget     int    `json:"budget_minutes" jsonschema:"Inclusive elapsed minutes from departure, including waiting and changes."`
	Transfers  *int   `json:"max_transfers,omitempty" jsonschema:"Changes of vehicle. Default two. Zero allows direct trips only."`
	Change     int    `json:"transfer_minutes,omitempty" jsonschema:"Minimum transfer buffer. Default five minutes. Published longer minima take precedence."`
}
type RouteQuery struct {
	Query
	Destination string `json:"destination_stop_id" jsonschema:"Exact GTFS stop ID. A platform selects its whole station."`
}
type Walk struct {
	Meters int `json:"max_walk_m,omitempty" jsonschema:"Maximum straight-line egress distance in metres. Default 750."`
	Speed  int `json:"walk_m_per_minute,omitempty" jsonschema:"Assumed walking metres per minute. Default 75."`
}
type IsoQuery struct {
	Query
	Walk
	Geometry string `json:"geometry,omitempty" jsonschema:"Default stations. Walk catchments are approximate per-station envelopes, not pedestrian routes."`
	Offset   int    `json:"offset,omitempty"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Default 20. Summary counts cover all stations."`
}
type Target struct {
	ID     string  `json:"id" jsonschema:"Distinct public destination identifier."`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Weight int     `json:"weight,omitempty" jsonschema:"Number of opportunities at this destination. Default one."`
}
type AccessQuery struct {
	Query
	Walk
	Targets []Target `json:"targets" jsonschema:"1 to 20 public destinations in WGS84. Do not send private locations."`
}

type Summary struct {
	Version     string       `json:"version"`
	Status      string       `json:"status"`
	Schedule    rail.Edition `json:"schedule"`
	Origin      string       `json:"origin_station_id"`
	Deadline    string       `json:"deadline"`
	ActiveDates []string     `json:"scanned_service_dates"`
	Missing     int          `json:"active_instances_without_times"`
	Reachable   int          `json:"reachable_stations" jsonschema:"Includes the station of departure."`
	Unlocated   int          `json:"reachable_stations_without_coordinates"`
	Rules       []string     `json:"rules"`
}
type Result[Q, R any] struct {
	Summary
	Request     Q              `json:"request"`
	Rows        []R            `json:"rows"`
	Destination string         `json:"destination_station_id,omitempty"`
	Elapsed     *int           `json:"elapsed_seconds,omitempty"`
	Arrival     string         `json:"arrival,omitempty"`
	Next        *int           `json:"next_offset,omitempty"`
	Access      *AccessSummary `json:"access,omitempty"`
	Map         *Collection    `json:"geojson,omitempty"`
	SHA         string         `json:"result_sha256,omitempty"`
}

func finish[Q, R any](r Result[Q, R]) (Result[Q, R], error) {
	raw, err := json.Marshal(r)
	if err != nil || len(raw) > 512<<10-100 {
		return Result[Q, R]{}, budget()
	}
	r.SHA = snapshot.Hash(raw)
	return r, nil
}

func invalid(s string) error { return &snapshot.Error{Code: "invalid_request", Message: s} }
func budget() error {
	return &snapshot.Error{Code: "budget_exceeded", Message: "Transit computation or page exceeds its bound. Reduce the time budget, page size or number of transfers."}
}

func start(ctx context.Context, root string, q *Query) (*network, error) {
	if q.Change == 0 {
		q.Change = 5
	}
	if q.Transfers == nil {
		n := 2
		q.Transfers = &n
	}
	at, err := time.Parse(time.RFC3339, q.Departure)
	if err != nil || strings.HasSuffix(q.Departure, "-00:00") {
		return nil, invalid("provide an unambiguous RFC3339 departure instant")
	}
	schedule, err := rail.LoadRouting(ctx, root, q.ScheduleID)
	if err != nil {
		return nil, err
	}
	return solve(ctx, schedule, *q, at)
}
