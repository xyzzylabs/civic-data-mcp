package traffic

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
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
	Reason string `json:"reason"`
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
func (c *Counts) add(row []string, stamp string, located bool) (bool, error) {
	if c.First == "" || stamp < c.First {
		c.First = stamp
	}
	if stamp > c.Last {
		c.Last = stamp
	}
	c.Rows++
	if s := c.States; s != nil {
		switch row[2] {
		case "0":
			s.NoData++
			return false, nil
		case "1":
			s.VeryFree++
		case "2":
			s.Free++
		case "3":
			s.Dense++
		case "4":
			s.VeryDense++
		case "5":
			s.Congestion++
		case "6":
			s.Closed++
		default:
			return false, fail("schema_changed", "unrecognized current traffic code")
		}
		if row[2] != "6" {
			s.LevelRows++
		}
		if located {
			s.LocatedCurrent++
		}
	} else {
		t := c.Travel
		seconds, err := strconv.ParseInt(row[3], 10, 32)
		if err != nil {
			return false, fail("schema_changed", "invalid current travel seconds")
		}
		switch row[1] {
		case "0":
			t.Unavailable++
			if seconds > 0 {
				t.UnavailablePositive++
			}
			return false, nil
		case "1":
			if seconds <= 0 {
				t.AvailableNonpositive++
				return false, nil
			}
		default:
			return false, fail("schema_changed", "invalid travel availability flag")
		}
		if c.Current == 0 || seconds < t.MinSeconds {
			t.MinSeconds = seconds
		}
		t.MaxSeconds = max(t.MaxSeconds, seconds)
		t.TotalSeconds += seconds
	}
	c.Current++
	return true, nil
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
	data, err := open(root, q.SnapshotID, &r.Evidence)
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
	meta, err := open(root, q.MetadataID, &r.Evidence)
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
		geometry, err := open(root, q.GeometryID, &r.Evidence)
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
	if err = r.scan(ctx, data, start, roads); err != nil {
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

func (r *Result) scan(ctx context.Context, data source, start time.Time, roads map[string]bool) error {
	q := r.Evidence.Request
	states := data.kind == "traffic"
	r.Summary = counters(states)
	hours := make([]Hour, r.ExpectedHours)
	label := func(i int) string { return start.Add(time.Duration(i) * time.Hour).Format(time.RFC3339) }
	for i := range hours {
		hours[i] = Hour{label(i), counters(states)}
	}

	ids := map[string]uint64{}
	current := map[string]bool{}
	// Source order can go backwards. Use exact ID and timestamp keys
	// across the entire selection to reject double-counted snapshots.
	keys := make([]uint64, 0, min(data.m.Counts.Rows, 2500000))
	stampIndex := 1
	if !states {
		stampIndex = 2
	}
	var stamp string
	var index int
	var key uint64
	_, err := tabular.Visit(data.m, data.index, data.raw, func(row []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := row[0]
		if q.ID != "" && q.ID != id {
			return nil
		}
		n, seen := ids[id]
		if !seen {
			if !validID.MatchString(id) {
				return fail("schema_changed", "invalid road identifier")
			}
			if len(ids) >= maxIDs {
				return fail("budget_exceeded", "too many road identifiers")
			}
			n = uint64(len(ids))
			ids[id] = n
		}
		// Many rows share a snapshot. Re-resolve the hour whenever
		// the timestamp changes, without assuming monotonic ordering.
		if stamp != row[stampIndex] {
			stamp = row[stampIndex]
			h, _, ok := layers.Period(data.kind, row, start.Location())
			index = -1
			if ok {
				index = int(h.Sub(start) / time.Hour)
				if index < 0 || index >= len(hours) {
					return fail("schema_changed", "timestamp outside edition")
				}
				// The validated timestamp contains only decimal digits.
				dayTime, _ := strconv.ParseUint(stamp[6:], 10, 32)
				key = dayTime * maxIDs
			}
		}
		if index < 0 {
			r.ExcludedClockRows++
			return nil
		}
		keys = append(keys, key+n)
		located := roads[id]
		live, err := hours[index].Counts.add(row, stamp, located)
		if err != nil {
			return err
		}
		if live {
			current[id] = true
		}
		_, err = r.Summary.add(row, stamp, located)
		return err
	})
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return fail("outside_coverage", "id_tram not present in the selected month")
	}
	slices.Sort(keys)
	for i := 1; i < len(keys); i++ {
		if keys[i] == keys[i-1] {
			return fail("schema_changed", "duplicate idTram and timestamp")
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	r.IDs = len(ids)
	r.CurrentIDs = len(current)
	if g := r.Geometry; g != nil {
		for id := range ids {
			if !roads[id] {
				g.MissingIDs = append(g.MissingIDs, id)
			}
		}
		slices.Sort(g.MissingIDs)
	}
	for i, h := range hours {
		if h.Counts.Rows > 0 {
			r.ReportedHours++
		}
		if h.Counts.Current > 0 {
			r.CurrentHours++
			continue
		}
		reason := "no_rows"
		if h.Counts.Rows > 0 {
			reason = "no_current"
		}
		n := len(r.Gaps)
		if n > 0 && r.Gaps[n-1].Reason == reason && r.Gaps[n-1].End == h.Start {
			r.Gaps[n-1].End = label(i + 1)
		} else {
			r.Gaps = append(r.Gaps, Gap{h.Start, label(i + 1), reason})
		}
	}
	r.MissingHours = r.ExpectedHours - r.CurrentHours
	stop := min(q.Offset+q.Limit, len(hours))
	r.Hours = hours[q.Offset:stop]
	if stop < len(hours) {
		r.Next = stop
	}
	return nil
}
