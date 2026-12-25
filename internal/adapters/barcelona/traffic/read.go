package traffic

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

type Request struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"Monthly TRAMS or ITINERARIS snapshot from civic-traffic."`
	MetadataID string `json:"metadata_snapshot_id" jsonschema:"Corresponding municipal field definitions."`
	GeometryID string `json:"geometry_snapshot_id,omitempty" jsonschema:"Road polylines. Required for TRAMS and rejected for ITINERARIS."`
	RoadClock  string `json:"road_clock" jsonschema:"Set Europe/Madrid explicitly to assume a local clock for unzoned source labels."`
	ID         string `json:"id_tram,omitempty" jsonschema:"Optional exact source code including leading zeroes."`
	Offset     int    `json:"offset,omitempty" jsonschema:"Elapsed hours since local month start. Default 0."`
	Limit      int    `json:"limit" jsonschema:"Page length in hours from 1 to 20. Summary always covers the selected month."`
}

type Evidence struct {
	Transform     string   `json:"transform"`
	Synthetic     bool     `json:"synthetic"`
	Inputs        []Source `json:"inputs"`
	Request       Request  `json:"request"`
	RequestSHA256 string   `json:"request_sha256"`
	OutputSHA256  string   `json:"output_sha256,omitempty"`
}

type States struct {
	NoData         int `json:"no_data_0"`
	VeryFree       int `json:"very_free_1"`
	Free           int `json:"free_2"`
	Dense          int `json:"dense_3"`
	VeryDense      int `json:"very_dense_4"`
	Congestion     int `json:"congestion_5"`
	Closed         int `json:"closed_6"`
	LevelRows      int `json:"level_rows"`
	LocatedCurrent int `json:"located_current_rows"`
}

type Travel struct {
	Unavailable          int   `json:"unavailable"`
	UnavailablePositive  int   `json:"unavailable_positive"`
	AvailableNonpositive int   `json:"available_nonpositive"`
	TotalSeconds         int64 `json:"total_seconds"`
	MinSeconds           int64 `json:"min_seconds,omitempty"`
	MaxSeconds           int64 `json:"max_seconds,omitempty"`
}

type Counts struct {
	First   string  `json:"first_label,omitempty"`
	Last    string  `json:"last_label,omitempty"`
	Rows    int     `json:"rows"`
	Current int     `json:"current_rows"`
	States  *States `json:"states,omitempty"`
	Travel  *Travel `json:"travel,omitempty"`
}

type Hour struct {
	Start  string `json:"start"`
	Counts Counts `json:"counts"`
}

type Gap struct {
	Start  string `json:"start"`
	End    string `json:"end_exclusive"`
	Reason string `json:"reason" jsonschema:"no_rows, no_current or ambiguous_local_hour"`
}

type Geometry struct {
	ReferenceIDs int         `json:"reference_ids"`
	InvalidLines int         `json:"invalid_lines"`
	MissingIDs   []string    `json:"missing_ids"`
	Line         [][]float64 `json:"selected_line_lon_lat,omitempty"`
}

type Result struct {
	Source            string    `json:"source"`
	Month             string    `json:"month"`
	ExpectedHours     int       `json:"expected_hours"`
	ReportedHours     int       `json:"reported_hours"`
	CurrentHours      int       `json:"current_hours"`
	MissingHours      int       `json:"missing_hours"`
	ExcludedClockRows int       `json:"excluded_clock_rows"`
	IDs               int       `json:"ids"`
	CurrentIDs        int       `json:"current_ids"`
	Summary           Counts    `json:"summary"`
	Geometry          *Geometry `json:"geometry,omitempty"`
	Gaps              []Gap     `json:"gaps"`
	Hours             []Hour    `json:"hours"`
	Next              int       `json:"next_offset,omitempty"`
	Warnings          []string  `json:"warnings"`
	Evidence          Evidence  `json:"evidence"`
}

var validID = regexp.MustCompile("^[0-9]{1,16}$")

const maxIDs = 4096

// Keep exact codes and validate all vertices, including interior points.
// Bad coordinates remain unlocated. Ambiguous keys fail the replay.
func (s source) roads(ctx context.Context, selected string) (map[string]bool, *Geometry, error) {
	if s.kind != "road-map" {
		return nil, nil, fail("invalid_request", "expected Barcelona road segment geometry")
	}
	g := &Geometry{ReferenceIDs: s.m.Counts.Rows, MissingIDs: []string{}}
	if g.ReferenceIDs > maxIDs {
		return nil, nil, fail("budget_exceeded", "too many road polylines")
	}
	lines := map[string]bool{}
	var area layers.Area
	_, err := tabular.Visit(s.m, s.index, s.raw, func(row []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := row[0]
		if _, ok := lines[id]; ok || !validID.MatchString(id) {
			return fail("schema_changed", "invalid or duplicate Tram geometry key")
		}
		lines[id] = false
		if len(row[2]) > 16384 {
			return fail("budget_exceeded", "oversize road geometry")
		}
		if _, err := area.Road(row[2]); err != nil {
			g.InvalidLines++
			return nil
		}
		fields := strings.Split(row[2], ",")
		var line [][]float64
		distinct := false
		for i := 0; i < len(fields); i += 2 {
			lon, _ := strconv.ParseFloat(strings.TrimSpace(fields[i]), 64)
			lat, _ := strconv.ParseFloat(strings.TrimSpace(fields[i+1]), 64)
			if i > 0 && (lon != line[0][0] || lat != line[0][1]) {
				distinct = true
			}
			line = append(line, []float64{lon, lat})
		}
		if !distinct {
			g.InvalidLines++
			return nil
		}
		lines[id] = true
		if id == selected {
			g.Line = line
		}
		return nil
	})
	return lines, g, err
}

func counters(states bool) Counts {
	if states {
		return Counts{States: &States{}}
	}
	return Counts{Travel: &Travel{}}
}

// add consumes only current observations. Forecasts, trends and reference
// fields never affect the counts or the classification of an observation.
func (c *Counts) add(o observation, stamp string, located bool) bool {
	if c.First == "" || stamp < c.First {
		c.First = stamp
	}
	if stamp > c.Last {
		c.Last = stamp
	}
	c.Rows++
	if s := c.States; s != nil {
		switch o.code {
		case '0':
			s.NoData++
			return false
		case '1':
			s.VeryFree++
		case '2':
			s.Free++
		case '3':
			s.Dense++
		case '4':
			s.VeryDense++
		case '5':
			s.Congestion++
		case '6':
			s.Closed++
		}
		if o.code != '6' {
			s.LevelRows++
		}
		if located {
			s.LocatedCurrent++
		}
	} else {
		t := c.Travel
		seconds := int64(o.seconds)
		switch o.code {
		case '0':
			t.Unavailable++
			if seconds > 0 {
				t.UnavailablePositive++
			}
			return false
		case '1':
			if seconds <= 0 {
				t.AvailableNonpositive++
				return false
			}
		}
		if c.Current == 0 || seconds < t.MinSeconds {
			t.MinSeconds = seconds
		}
		t.MaxSeconds = max(t.MaxSeconds, seconds)
		t.TotalSeconds += seconds
	}
	c.Current++
	return true
}

func Read(ctx context.Context, root string, q Request) (Result, error) {
	if q.RoadClock != clock || q.Offset < 0 || q.Limit < 1 || q.Limit > 20 || q.ID != "" && !validID.MatchString(q.ID) {
		return Result{}, fail("invalid_request", "expected Europe/Madrid, nonnegative offset, limit 1–20 and optional numeric id_tram")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	r := Result{Gaps: []Gap{}, Evidence: Evidence{Transform: "barcelona-current-traffic/v1", Request: q},
		Warnings: []string{"Source timestamps have no offset. Europe/Madrid is assumed. Ambiguous or nonexistent hours are excluded.",
			"One current record suffices for hour presence. Counts are observations, not vehicle counts or complete-hour coverage."}}
	key := indexKey{q.SnapshotID, q.MetadataID, q.GeometryID, q.RoadClock}
	idx := months.lookup(key)
	data, err := open(root, q.SnapshotID, &r.Evidence, idx != nil)
	if err != nil {
		return Result{}, err
	}
	start, end, err := data.month()
	if err != nil {
		return Result{}, err
	}
	r.Month = data.m.DeclaredMonth
	r.ExpectedHours = int(end.Sub(start) / time.Hour)
	if q.Offset >= r.ExpectedHours {
		return Result{}, fail("invalid_request", "offset outside month")
	}
	meta, err := open(root, q.MetadataID, &r.Evidence, false)
	if err != nil {
		return Result{}, err
	}
	if err = meta.dictionary(data); err != nil {
		return Result{}, err
	}
	var roads map[string]bool
	if data.kind == "traffic" {
		r.Source = "TRAMS"
		r.Warnings = append(r.Warnings, "The historical definition names estatActual. Applying the real-time legend is provisional. Zero means no data, 6 indicates a closure and codes 1–5 are ordinal.",
			"Geometry matches Tram by exact identifier. The snapshot does not establish historical geometry or direction.")
		geometry, err := open(root, q.GeometryID, &r.Evidence, false)
		if err != nil {
			return Result{}, err
		}
		roads, r.Geometry, err = geometry.roads(ctx, q.ID)
		if err != nil {
			return Result{}, err
		}
	} else {
		if q.GeometryID != "" {
			return Result{}, fail("invalid_request", "ITINERARIS has no verified geometry crosswalk")
		}
		r.Source = "ITINERARIS"
		r.Warnings = append(r.Warnings, "Current travel seconds require infoDisponible=1 and tempsActual>0. Treat as a related diagnostic. Shared identifiers do not verify the segment crosswalk.")
	}
	if tabular.HasItineraryRepeat(data.m) {
		r.Evidence.Transform += "+exact-prefix-v1"
		r.Warnings = append(r.Warnings, "Original bytes retained. The verified June 2024 edition repeats the header and the 78 rows at 20240601080555. Counted the header and block once after exact byte checks.")
	}
	if idx == nil {
		idx, err = buildIndex(ctx, data, start, r.ExpectedHours, roads)
		if err != nil {
			return Result{}, err
		}
		months.store(key, idx)
	}
	if err = idx.page(ctx, &r, start, roads); err != nil {
		return Result{}, err
	}
	b, err := json.Marshal(q)
	if err != nil {
		return Result{}, err
	}
	r.Evidence.RequestSHA256 = snapshot.Hash(b)
	b, err = json.Marshal(r)
	if err != nil {
		return Result{}, err
	}
	r.Evidence.OutputSHA256 = snapshot.Hash(b)
	return r, nil
}
