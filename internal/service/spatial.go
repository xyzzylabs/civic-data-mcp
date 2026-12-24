package service

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/weather"
)

type SpatialRequest struct {
	NoiseID     string  `json:"noise_snapshot_id,omitempty" jsonschema:"Minute noise. Pair with equipment_snapshot_id."`
	EquipmentID string  `json:"equipment_snapshot_id,omitempty" jsonschema:"Noise equipment register"`
	StatusID    string  `json:"status_snapshot_id,omitempty" jsonschema:"Bicing status. Pair with info_snapshot_id."`
	InfoID      string  `json:"info_snapshot_id,omitempty" jsonschema:"Bicing location history"`
	WeatherID   string  `json:"weather_snapshot_id,omitempty" jsonschema:"Hourly XEMA, Dispensari, NASA POWER for Barcelona or municipal daily weather. Pair with weather_station."`
	Station     string  `json:"weather_station,omitempty" jsonschema:"power:barcelona for model context, dispensari for port weather, D5, X4 or X8 for XEMA and municipal daily data. Weather is independent of radius."`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	CRS         string  `json:"crs"`
	Radius      float64 `json:"radius_m" jsonschema:"Inclusive search radius in metres, 1 to 10000"`
	Start       string  `json:"start" jsonschema:"Inclusive local whole hour with offset"`
	End         string  `json:"end" jsonschema:"Exclusive local whole hour with offset"`
	Timezone    string  `json:"timezone"`
	Grain       string  `json:"grain"`
	Policy      string  `json:"location_policy,omitempty" jsonschema:"observed uses position as of each status update. stable uses the first monthly position and drops stations moving over 25 m."`
	Limit       int     `json:"limit,omitempty"`
	Cursor      string  `json:"cursor,omitempty"`
}

type Nearest struct {
	ID     string  `json:"id"`
	Meters float64 `json:"meters"`
}
type NoiseHour struct {
	CompleteIDs *int             `json:"complete_ids,omitempty"`
	NearestLAeq *float64         `json:"nearest_hourly_laeq_db,omitempty"`
	Eligible    int              `json:"registered_ids"`
	Reporting   int              `json:"reporting_ids"`
	Boundary    int              `json:"date_boundary_ids"`
	Unlocated   int              `json:"unlocated_ids_citywide"`
	Outside     int              `json:"outside_ids"`
	Nearest     *Nearest         `json:"nearest_reporting"`
	Levels      *snapshot.Levels `json:"levels"`
}
type BicingHour struct {
	Reporting    int      `json:"reporting_ids"`
	Fresh        int      `json:"fresh_ids"`
	Unlocated    int      `json:"unlocated_rows_citywide"`
	Moved        int      `json:"excluded_moved_rows_citywide"`
	Outside      int      `json:"outside_rows"`
	Rows         int      `json:"rows"`
	FreshRows    int      `json:"fresh_rows"`
	MissingBikes int      `json:"missing_bike_ids"`
	Bikes        *int     `json:"bikes"`
	Nearest      *Nearest `json:"nearest_reporting"`
}
type JoinedHour struct {
	Start       string        `json:"start"`
	Noise       *NoiseHour    `json:"noise"`
	Bicing      *BicingHour   `json:"bicing"`
	Both        *bool         `json:"both_reporting"`
	SharedCells *int          `json:"shared_cells"`
	FreshCells  *int          `json:"fresh_shared_cells"`
	Weather     *weather.Hour `json:"weather"`
}
type Spatial struct {
	Daily      []weather.Day  `json:"daily_context,omitempty"`
	Version    string         `json:"version"`
	Request    SpatialRequest `json:"request"`
	EvidenceID string         `json:"evidence_id"`
	Hours      int            `json:"window_hours"`
	Distance   string         `json:"distance"`
	Grid       string         `json:"grid"`
	Rules      []string       `json:"rules"`
	Warnings   []string       `json:"warnings"`
	Rows       []JoinedHour   `json:"rows"`
	Next       string         `json:"next_cursor"`
}

func (q *SpatialRequest) validate() error {
	if q.NoiseID == "" && q.StatusID == "" || (q.NoiseID == "") != (q.EquipmentID == "") || (q.StatusID == "") != (q.InfoID == "") {
		return fail("invalid_request", "provide at least one complete pair of noise/equipment or status/info snapshots")
	}
	if (q.WeatherID == "") != (q.Station == "") || q.WeatherID != "" && q.Station != weather.PortStation && q.Station != powerBarcelona && !weather.ValidStation(q.Station) {
		return fail("invalid_request", "pair weather_snapshot_id with weather_station power:barcelona, dispensari, D5, X4 or X8")
	}
	if q.CRS != "EPSG:4326" || !(q.Lat >= 41.3 && q.Lat <= 41.48 && q.Lon >= 2.05 && q.Lon <= 2.25 && q.Radius >= 1 && q.Radius <= 10000) {
		return fail("invalid_request", "expected WGS84 point within the Barcelona pilot bounds and radius 1 to 10000 m")
	}
	if q.Policy == "" {
		q.Policy = "observed"
	}
	if q.Policy != "observed" && q.Policy != "stable" || q.Policy == "stable" && q.StatusID == "" {
		return fail("invalid_request", "expected observed or stable Bicing location policy")
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Timezone != "Europe/Madrid" || q.Grain != "hour" || q.Limit < 1 || q.Limit > 20 {
		return fail("invalid_request", "use Europe/Madrid, hour grain and a limit from 1 to 20")
	}
	return nil
}

// Page by elapsed hour. The two local hours during the autumn change of
// offset have distinct instants, offsets and continuation positions.
func (q SpatialRequest) window() (time.Time, int, int, string, error) {
	zero := time.Time{}
	loc, err := time.LoadLocation(q.Timezone)
	if err != nil {
		return zero, 0, 0, "", fail("timezone_unavailable", "unknown source zone")
	}
	a, err := boundary(q.Start, loc)
	if err != nil {
		return zero, 0, 0, "", err
	}
	b, err := boundary(q.End, loc)
	if err != nil {
		return zero, 0, 0, "", err
	}
	_, end, err := snapshot.Month(a.Format("2006-01"), q.Timezone)
	if err != nil {
		return zero, 0, 0, "", err
	}
	if !a.Before(b) {
		return zero, 0, 0, "", fail("invalid_request", "end must follow start")
	}
	if b.After(end) {
		return zero, 0, 0, "", fail("outside_coverage", "window crosses monthly snapshot boundary")
	}
	n := int(b.Sub(a) / time.Hour)
	cur := q.Cursor
	q.Cursor = ""
	raw, _ := json.Marshal(q)
	token := func(i int) string { return fmt.Sprintf("%d.%s", i, snapshot.Hash(fmt.Appendf(raw, "/%d", i))) }
	offset := 0
	if cur != "" {
		prefix, _, _ := strings.Cut(cur, ".")
		offset, err = strconv.Atoi(prefix)
		if err != nil || offset <= 0 || offset >= n || offset%q.Limit != 0 || cur != token(offset) {
			return zero, 0, 0, "", fail("invalid_request", "invalid spatial cursor")
		}
	}
	count := min(q.Limit, n-offset)
	next := ""
	if offset+count < n {
		next = token(offset + count)
	}
	return a.Add(time.Duration(offset) * time.Hour), n, count, next, nil
}

const powerBarcelona = "power:barcelona"

type layers struct {
	power     *weather.PowerIndex
	sources   []snapshot.Snapshot
	noise     []snapshot.Hour
	energy    bool
	levels    bool
	equipment *equipment.Index
	status    *bicing.Status
	info      *bicing.Locations
	weather   *weather.Index
	port      *weather.PortIndex
	daily     *weather.DailyIndex
}

func (l *layers) load(root string, q SpatialRequest, month string) error {
	for i, id := range []string{q.NoiseID, q.EquipmentID, q.StatusID, q.InfoID, q.WeatherID} {
		if id == "" {
			continue
		}
		m, b, err := snapshot.LoadIndex(root, id)
		if err != nil {
			return err
		}
		if m.Profile != nil && !(i == 4 && m.Profile.City == "barcelona" && weather.IsPower(m)) {
			return fail("incompatible_snapshots", "Barcelona spatial queries require Barcelona sources")
		}
		if m.Timezone != q.Timezone || m.DeclaredMonth != month || len(l.sources) > 0 && l.sources[0].Source.Input.Synthetic != m.Input.Synthetic {
			return fail("incompatible_snapshots", "use snapshots from the requested month, timezone and same synthetic or publisher scope")
		}
		l.sources = append(l.sources, snapshot.Snapshot{ID: id, Source: m})
		switch i {
		case 0:
			_, l.noise, err = snapshot.DecodeHours(m, b)
			l.energy = m.Transform == snapshot.EnergyTransform
			l.levels = m.Transform == snapshot.LevelTransform || l.energy
		case 1:
			l.equipment, err = equipment.Decode(m, b)
		case 2:
			l.status, err = bicing.DecodeStatus(m, b)
		case 3:
			l.info, err = bicing.DecodeLocations(m, b)
		case 4:
			if (q.Station == weather.PortStation) != (m.Transform == weather.PortVersion) || (q.Station == powerBarcelona) != (m.Transform == weather.PowerVersion) {
				return fail("incompatible_snapshots", "weather_station does not belong to this weather source")
			}
			if m.Transform == weather.PowerVersion {
				l.power, err = weather.DecodePower(m, b)
			} else if m.Transform == weather.PortVersion {
				l.port, err = weather.DecodePort(m, b)
			} else if m.Transform == weather.DailyVersion {
				l.daily, err = weather.DecodeDaily(m, b)
			} else {
				l.weather, err = weather.Decode(m, b)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func QuerySpatial(root string, q SpatialRequest) (Spatial, error) {
	r, err := spatialReceipt(root, q)
	if err != nil {
		return Spatial{}, err
	}
	return *r.Spatial, nil
}

func spatialReceipt(root string, q SpatialRequest) (Receipt, error) {
	if err := q.validate(); err != nil {
		return Receipt{}, err
	}
	first, n, count, next, err := q.window()
	if err != nil {
		return Receipt{}, err
	}
	var l layers
	if err = l.load(root, q, first.Format("2006-01")); err != nil {
		return Receipt{}, err
	}
	out := l.describe(q, n, count, next)
	if err = l.join(&out, first, nil); err != nil {
		return Receipt{}, err
	}
	body, err := json.Marshal(out)
	if err != nil {
		return Receipt{}, fail("schema_changed", "invalid spatial result")
	}
	digest := snapshot.Hash(body)
	raw, _ := json.Marshal(q)
	out.EvidenceID = "geo1." + base64.RawURLEncoding.EncodeToString(raw) + "." + digest
	primary := l.sources[0]
	return Receipt{Version: "get_evidence/v1", EvidenceID: out.EvidenceID, SnapshotID: primary.ID, Source: primary.Source, Additional: l.sources[1:], Spatial: &out, ResultSHA256: digest}, nil
}

func spatialEvidence(root, id string) (Receipt, error) {
	encoded, digest, ok := strings.Cut(strings.TrimPrefix(id, "geo1."), ".")
	b, err := base64.RawURLEncoding.DecodeString(encoded)
	invalid := fail("evidence_unavailable", "invalid or unknown spatial receipt")
	var q SpatialRequest
	if !ok || !snapshot.DigestPattern.MatchString(digest) || err != nil || json.Unmarshal(b, &q) != nil {
		return Receipt{}, invalid
	}
	r, err := spatialReceipt(root, q)
	if err != nil {
		return Receipt{}, err
	}
	if id != r.EvidenceID {
		return Receipt{}, invalid
	}
	return r, nil
}

func (l *layers) describe(q SpatialRequest, n, count int, next string) Spatial {
	out := Spatial{Version: "query_spatial/v1", Request: q, Hours: n, Next: next, Rows: make([]JoinedHour, count),
		Distance: "Inclusive local equirectangular distance in metres using mean latitude and Earth radius 6371000 m.",
		Grid:     "250 m squares anchored at 41 N, 2 E with longitude scaled at 41.4 N. Shared cells require reports from both layers inside the circle in the same elapsed hour.",
		Rules:    []string{"Elapsed hours in [start,end). Unlocated and movement losses precede radius filtering. Outside counts include only located reports."},
		Warnings: []string{"Same-hour presence does not establish simultaneity or a causal relationship."}}
	if l.sources[0].Source.Input.Synthetic {
		out.Warnings = append(out.Warnings, "Synthetic fixture. No publisher measurements.")
	}
	if l.noise != nil {
		out.Rules = append(out.Rules, "Registered IDs have a plausible point on the date. Both endpoint dates count. Boundary IDs are reporting monitors on installation or removal dates.")
		if l.energy {
			out.Rules = append(out.Rules, "Levels retain minute extrema. Count complete monitors with exactly one numeric observation per minute and no other keyed rows. The nearest reporting monitor has hourly LAeq in dB only when complete.")
		} else if l.levels {
			out.Rules = append(out.Rules, "Levels are numeric minute rows and their extrema in source units (dB inferred). Repeated keys count. No calibration or hourly LAeq is inferred.")
		} else {
			out.Warnings = append(out.Warnings, "Presence-only noise index. Import with -levels to include minute extrema.")
		}
	}
	if l.status != nil {
		out.Rules = append(out.Rules, "Fresh requires IN_SERVICE and a report lag from 0 to 900 seconds. Bikes sum the last fresh in-radius update per station in the hour. A missing total or no fresh station gives null.")
		out.Warnings = append(out.Warnings, "Bikes are asynchronous inventories, not trips. The number of all eligible stations is unknown because location and status streams can have gaps.")
		if q.Policy == "stable" {
			out.Warnings = append(out.Warnings, "Retrospective selection uses the full month. Exclude movements over 25 m and use each first plausible point without a contemporaneous check.")
		} else {
			out.Rules = append(out.Rules, "Use the latest information tick at or before each status update, at most 900 seconds old. No carry across an absent station.")
		}
	}
	if l.daily != nil {
		out.Warnings = append(out.Warnings, "Daily context lists raw TM and PPT by matching date label at the selected station. Day boundaries, units and status are not verified. No hourly weather is assigned.")
	}
	if l.power != nil {
		out.Rules = append(out.Rules, "NASA POWER MERRA-2 for Barcelona. One hourly grid estimate per variable, independent of radius. Interpret HR in UTC as the hour start. Temperature in °C and corrected precipitation in mm over the hour.")
		out.Warnings = append(out.Warnings, "Regional reanalysis cannot establish rainfall or temperature at the selected point. Other cities can share the same series.")
	}
	if l.port != nil {
		out.Rules = append(out.Rules, "Port de Barcelona, Dispensari 01, independent of radius. Six usable ten-minute records per variable yield a mean temperature (°C) and total precipitation (mm). UTC reading times are treated as interval ends.")
		out.Warnings = append(out.Warnings, "The port CSV has no row-level quality flags. usable_unflagged counts numeric records. Interval-end alignment is inferred from the port report.")
	}
	if l.weather != nil {
		out.Rules = append(out.Rules, "Weather uses the selected station independently of radius. Two validated half-hours are required per variable for mean temperature (°C) and total precipitation (mm).")
	}
	return out
}
