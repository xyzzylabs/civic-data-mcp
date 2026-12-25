package spatial

import (
	"context"
	"encoding/json"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/railbike"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type RailContextRequest struct {
	rail.AnchorRequest
	Start         string  `json:"start" jsonschema:"Inclusive Europe/Madrid whole hour with offset."`
	End           string  `json:"end" jsonschema:"Exclusive end within the same monthly edition."`
	Radius        float64 `json:"radius_m" jsonschema:"Noise and bicycle radius in metres. Also the default XEMA radius."`
	NoiseID       string  `json:"noise_snapshot_id,omitempty"`
	EquipmentID   string  `json:"equipment_snapshot_id,omitempty"`
	StatusID      string  `json:"status_snapshot_id,omitempty"`
	InfoID        string  `json:"info_snapshot_id,omitempty"`
	BikeID        string  `json:"bike_snapshot_id,omitempty" jsonschema:"Verified GBFS 3.0 edition. Use instead of the two historical Bicing IDs."`
	WeatherID     string  `json:"weather_snapshot_id,omitempty"`
	Station       string  `json:"weather_station,omitempty" jsonschema:"XEMA D5, X4 or X8 with radius check, or explicitly selected dispensari or power:barcelona hourly reference."`
	WeatherRadius float64 `json:"weather_radius_m,omitempty" jsonschema:"XEMA only. Inclusive maximum distance in metres."`
}
type BikeContext struct {
	Published bool `json:"published"`
	Within    int  `json:"within_radius"`
	Fresh     int  `json:"fresh_operational"`
	Stale     int  `json:"stale"`
	Future    int  `json:"future"`
	Missing   int  `json:"missing"`
	Offline   int  `json:"offline"`
	Bikes     *int `json:"bikes"`
	Docks     *int `json:"docks"`
}
type ContextRow struct {
	Event           rail.Anchor  `json:"anchor"`
	Hour            JoinedHour   `json:"hour"`
	GBFS            *BikeContext `json:"gbfs,omitempty"`
	WeatherDistance *float64     `json:"weather_distance_m,omitempty"`
	WeatherScope    string       `json:"weather_scope,omitempty"`
}
type RailContext struct {
	Request   RailContextRequest `json:"request"`
	Selection rail.Selection     `json:"selection"`
	GBFS      *railbike.Receipt  `json:"gbfs_snapshot,omitempty"`
	Rows      []ContextRow       `json:"rows"`
	Notes     []string           `json:"notes"`
	Digest    string             `json:"result_sha256,omitempty"`
}

// Verified Barcelona station metadata from the pinned yqwd-vj5e edition
// (2026-12-18, SHA-256 40d518761f4704e6eff05f45c45aa6b7adcb53f7c8f0bc2f2ce8e04e5f0ee485).
var xemaPoints = map[string]bicing.Run{
	"D5": {Lat: 41.41864, Lon: 2.12379},
	"X4": {Lat: 41.38386, Lon: 2.16774},
	"X8": {Lat: 41.37922, Lon: 2.10537},
}

func (q RailContextRequest) spatial() (SpatialRequest, error) {
	s := SpatialRequest{Start: q.Start, End: q.End, Radius: q.Radius, NoiseID: q.NoiseID, EquipmentID: q.EquipmentID, StatusID: q.StatusID, InfoID: q.InfoID, WeatherID: q.WeatherID, Station: q.Station, Timezone: "Europe/Madrid", Grain: "hour", Policy: "observed", CRS: "EPSG:4326", Limit: 1}
	if (q.NoiseID == "") != (q.EquipmentID == "") || (q.StatusID == "") != (q.InfoID == "") || (q.Station == "") != (q.WeatherID == "") || q.StatusID != "" && q.BikeID != "" {
		return s, fail("invalid_request", "pair monthly layers and choose one Bicing format")
	}
	if q.NoiseID == "" && q.StatusID == "" && q.BikeID == "" && q.WeatherID == "" {
		return s, fail("invalid_request", "select at least one context layer")
	}
	_, xema := xemaPoints[q.Station]
	if q.Station != "" && !xema && q.Station != weather.PortStation && q.Station != PowerBarcelona {
		return s, fail("invalid_request", "unknown weather reference")
	}
	if !(q.Radius >= 1 && q.Radius <= 10000) || q.WeatherRadius != 0 && (!xema || !(q.WeatherRadius >= 1 && q.WeatherRadius <= 50000)) {
		return s, fail("invalid_request", "invalid radius or unsupported weather radius")
	}
	return s, nil
}

func (q RailContextRequest) at(l *layers, gbfs *railbike.Index, base SpatialRequest, a rail.Anchor) (ContextRow, error) {
	at, err := time.Parse(time.RFC3339, a.At)
	if err != nil {
		return ContextRow{}, fail("invalid_request", "invalid anchor time")
	}
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		return ContextRow{}, err
	}
	first := at.In(loc).Truncate(time.Hour)
	base.Lat, base.Lon = a.Lat, a.Lon
	page := Spatial{Request: base, Rows: make([]JoinedHour, 1)}
	if err := l.join(&page, first, nil); err != nil {
		return ContextRow{}, err
	}
	out := ContextRow{Event: a, Hour: page.Rows[0]}
	if p, ok := xemaPoints[q.Station]; ok {
		dist := p.Distance(bicing.Run{Lat: a.Lat, Lon: a.Lon})
		out.WeatherDistance = &dist
		out.WeatherScope = "station_in_radius"
		r := q.WeatherRadius
		if r == 0 {
			r = q.Radius
		}
		if dist > r {
			out.Hour.Weather = nil
			out.WeatherScope = "station_outside_radius"
		}
	} else if q.Station != "" {
		out.WeatherScope = "explicit_hourly_reference"
	}
	if gbfs != nil {
		b, err := gbfs.Near(a.Lat, a.Lon, q.Radius, at)
		if err != nil {
			return ContextRow{}, err
		}
		out.GBFS = &BikeContext{Published: b.Published, Within: b.Within, Fresh: b.Stations, Missing: b.Missing, Stale: b.Stale, Future: b.Future, Offline: b.Offline}
		if b.Published && b.Stations > 0 {
			out.GBFS.Bikes = &b.Bikes
			out.GBFS.Docks = &b.Docks
		}
	}
	return out, nil
}

// The separate measurement store is operator-controlled. Tool clients send
// content IDs only. Every requested layer must verify before returning rows.
func JoinRail(ctx context.Context, root, measurements string, q RailContextRequest) (RailContext, error) {
	if measurements == "" {
		measurements = root
	}
	req, err := q.spatial()
	if err != nil {
		return RailContext{}, err
	}
	first, hours, _, _, err := req.window()
	if err != nil {
		return RailContext{}, err
	}
	sel, err := rail.Select(ctx, root, q.AnchorRequest, first, first.Add(time.Duration(hours)*time.Hour))
	if err != nil {
		return RailContext{}, err
	}
	var l layers
	if err := l.load(measurements, req, first.Format("2006-01")); err != nil {
		return RailContext{}, err
	}
	if l.daily != nil {
		return RailContext{}, fail("incompatible_snapshots", "hourly weather required")
	}
	if len(l.sources) > 0 && l.sources[0].Source.Input.Synthetic {
		return RailContext{}, fail("incompatible_snapshots", "railway context requires publisher measurements")
	}
	out := RailContext{Request: q, Selection: sel, Rows: []ContextRow{}, Notes: []string{
		"Barcelona pilot bounds. Counts and exclusions refer to candidate anchors before pagination. Hourly values are retrospective context, not simultaneous observations or evidence of causation.",
	}}
	if q.Mode == "station" {
		out.Notes = append(out.Notes, "Site-only window using this edition's coordinates. No train service or historical location is asserted.")
	}
	if q.Mode == "forecast" || q.Mode == "scheduled" {
		out.Notes = append(out.Notes, "A forecast or timetable is not an observed arrival. Context at the event can postdate the forecast.")
	}
	if q.StatusID != "" {
		out.Notes = append(out.Notes, "Monthly Bicing uses the last fresh inventory in the entire hour, with station coordinates as of each update.")
	}
	if q.Station == weather.PortStation || q.Station == PowerBarcelona {
		out.Notes = append(out.Notes, "Named weather reference for the same elapsed hour. No proximity assumption or interpolation.")
	}
	var bikes *railbike.Index
	if q.BikeID != "" {
		bikes, err = railbike.Load(measurements, q.BikeID)
		if err != nil {
			return RailContext{}, err
		}
		out.GBFS = &bikes.Receipt
		out.Notes = append(out.Notes, "GBFS requires prior publication and an operational station reporting within 900 seconds before the anchor. Missing stock is null.")
	}
	for _, a := range sel.Anchors {
		if ctx.Err() != nil {
			return RailContext{}, ctx.Err()
		}
		row, err := q.at(&l, bikes, req, a)
		if err != nil {
			return RailContext{}, err
		}
		out.Rows = append(out.Rows, row)
	}
	b, err := json.Marshal(out)
	if err != nil || len(b) > 512<<10 {
		return RailContext{}, fail("budget_exceeded", "reduce the railway context page size")
	}
	out.Digest = snapshot.Hash(b)
	return out, nil
}
