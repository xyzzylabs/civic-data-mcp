package portaljoin

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Each enabled predicate must match. A join never silently falls back to
// fewer predicates when one side lacks a usable key.
type Request struct {
	DiskIndex           bool     `json:"disk_index,omitempty" jsonschema:"Stream two pinned CSV or flat Parquet inputs. Build a private temporary disk index. Explicit points, times, municipality or scalar keys only. Omit stream_left and unique_pairs."`
	StreamLeft          bool     `json:"stream_left,omitempty" jsonschema:"Stream a pinned CSV or Parquet left input against an indexed right input. Specify left.space_fields for point predicates, left.time_fields and grain for time, and source_timezone for floating clocks."`
	ExcludeSuspectDates bool     `json:"exclude_suspect_dates,omitempty" jsonschema:"Omit possible sentinel dates documented for specific expanded samples."`
	SpatialPredicate    string   `json:"spatial_predicate,omitempty" jsonschema:"Topological relation from left to right. At least one side must contain polygons."`
	IncludeIntersection bool     `json:"include_intersection,omitempty" jsonschema:"Return GeoJSON intersection geometry on matched pairs. For boundary_intersects return only the common boundary."`
	UniquePairs         bool     `json:"unique_pairs,omitempty" jsonschema:"Within one identical input return only pairs with left offset less than right offset."`
	Left                Input    `json:"left"`
	Right               Input    `json:"right"`
	Grain               string   `json:"grain,omitempty" jsonschema:"Match calendar buckets. Use YYYY-S1 or YYYY-S2 for semesters and YYYY-Q1 through YYYY-Q4 for quarters. Omit for a location-only join."`
	Timezone            string   `json:"timezone,omitempty" jsonschema:"Europe/Madrid (default) or UTC. Also applies to explicitly chosen floating times."`
	Start               string   `json:"start,omitempty" jsonschema:"Inclusive bucket label. Supply with end. Hour requires RFC3339 with offset."`
	End                 string   `json:"end,omitempty" jsonschema:"Exclusive bucket label."`
	PairRadiusM         float64  `json:"pair_radius_m,omitempty" jsonschema:"Inclusive distance threshold in metres. Compares point coordinates only."`
	TerritoryTableIDs   []string `json:"territory_table_ids,omitempty" jsonschema:"Verified municipal boundary table IDs. With same_municipality alone, match codes or uniquely contained geometries across municipalities. With territory_code, restrict a radius or polygon join to one municipality."`
	TerritoryCode       string   `json:"territory_code,omitempty" jsonschema:"Keep only rows wholly contained in this one six-digit municipality on both sides."`
	SameMunicipality    bool     `json:"same_municipality,omitempty" jsonschema:"Require matching Catalan municipality codes."`
	RequireComplete     bool     `json:"require_complete,omitempty" jsonschema:"Reject partial query results on either side."`
	Limit               int      `json:"limit,omitempty"`
	Offset              int      `json:"offset,omitempty"`
}

type Side struct {
	Scope        Scope          `json:"scope"`
	Space        *Candidate     `json:"space,omitempty"`
	Time         *Candidate     `json:"time,omitempty"`
	Municipality *Candidate     `json:"municipality,omitempty"`
	EligibleRows int            `json:"eligible_rows"`
	MatchedRows  int            `json:"matched_rows"`
	Excluded     map[string]int `json:"excluded"`
}

type Match struct {
	Intersection     Row      `json:"intersection,omitempty"`
	LeftOffset       int      `json:"left_offset"`
	RightOffset      int      `json:"right_offset"`
	LeftValues       Row      `json:"left_values,omitempty"`
	RightValues      Row      `json:"right_values,omitempty"`
	Bucket           string   `json:"bucket,omitempty"`
	DistanceM        *float64 `json:"distance_m,omitempty"`
	MunicipalityCode string   `json:"municipality_code,omitempty"`
	TerritoryCode    string   `json:"territory_code,omitempty" jsonschema:"Full six-digit code when matching by municipality with verified boundary tables."`
}
type Result struct {
	Execution          *Stats  `json:"execution,omitempty"`
	Version            string  `json:"version"`
	Request            Request `json:"request"`
	Left               Side    `json:"left"`
	Right              Side    `json:"right"`
	TotalPairs         int     `json:"total_pairs"`
	DistinctPointPairs *int    `json:"distinct_point_pairs,omitempty"`
	MatchedBuckets     *int    `json:"matched_buckets,omitempty"`
	Matches            []Match `json:"matches"`
	NextOffset         *int    `json:"next_offset,omitempty"`
	Note               string  `json:"note"`
	ResultSHA256       string  `json:"result_sha256,omitempty"`
}

var grains = []string{"year", "semester", "quarter", "month", "day", "hour"}
var layouts = map[string]string{"year": "2006", "month": "2006-01", "day": time.DateOnly, "hour": time.RFC3339}

type window struct {
	territories  *Territories
	rejectDates  []string
	suspectDates []string
	loc          *time.Location
	start, end   time.Time
}

// useTerritories also supports replay against an already verified index.
// An unfiltered request must never inherit an earlier territory restriction.
func (w *window) useTerritories(q Request, t *Territories) error {
	w.territories = nil
	if q.TerritoryCode == "" && len(q.TerritoryTableIDs) == 0 {
		return nil
	}
	if t == nil || !slices.Equal(t.ids, q.TerritoryTableIDs) {
		return invalid("territory_table_ids must match the loaded boundary tables in order")
	}
	if _, ok := t.Name(q.TerritoryCode); q.TerritoryCode != "" && !ok {
		return invalid("territory_code must match a six-digit municipality in the boundary tables")
	}
	w.territories = t
	return nil
}

func (q *Request) validate() (window, error) {
	var w window
	if q.DiskIndex {
		if q.StreamLeft || q.UniquePairs || q.SpatialPredicate != "" {
			return w, invalid("disk_index requires two distinct table inputs without stream_left, unique_pairs or polygon predicates")
		}
		for _, in := range []Input{q.Left, q.Right} {
			if len(in.files()) == 0 || in.FullCube || in.SnapshotID != "" || in.SampleID != "" || in.CaptureIDs != nil {
				return w, invalid("disk_index requires table_id or table_ids on each side")
			}
			if q.Grain != "" && len(in.TimeFields) == 0 || (q.PairRadiusM > 0 || q.assignMunicipality() && in.MunicipalityField == "") && len(in.SpaceFields) == 0 || q.SameMunicipality && !q.assignMunicipality() && in.MunicipalityField == "" {
				return w, invalid("disk_index requires explicit time, point and municipality fields for the requested predicates on both sides")
			}
		}
	}
	if q.StreamLeft {
		if q.UniquePairs || q.Left.TableID == "" && len(q.Left.TableIDs) == 0 || q.Left.FullCube || q.Left.SnapshotID != "" || q.Left.SampleID != "" || q.Left.CaptureIDs != nil {
			return w, invalid("stream_left requires a distinct left table_id or table_ids")
		}
		if q.SpatialPredicate == "" && q.PairRadiusM == 0 && q.Grain == "" && !q.SameMunicipality {
			return w, invalid("stream_left requires a spatial, municipal or time predicate. Omit it for pure equality")
		}
		if q.Grain != "" && len(q.Left.TimeFields) == 0 {
			return w, invalid("stream_left requires explicit left time_fields for grain")
		}
		if (q.SpatialPredicate != "" || q.PairRadiusM > 0 || q.assignMunicipality() && q.Left.MunicipalityField == "") && len(q.Left.SpaceFields) == 0 {
			return w, invalid("stream_left requires explicit left space_fields for points")
		}
		if q.SameMunicipality && !q.assignMunicipality() && q.Left.MunicipalityField == "" {
			return w, invalid("stream_left requires an explicit left municipality_field or municipal assignment")
		}
	}
	if q.ExcludeSuspectDates && (q.Grain == "" || (q.Left.SampleID == "" && q.Right.SampleID == "")) {
		return w, invalid("exclude_suspect_dates requires time and an expanded sample")
	}
	if q.Grain == "" && q.PairRadiusM == 0 && !q.SameMunicipality && q.SpatialPredicate == "" && len(q.Left.MatchFields) == 0 {
		return w, invalid("choose a spatial predicate, radius, time, municipality or equality keys")
	}
	if q.PairRadiusM != 0 && !(q.PairRadiusM >= 1 && q.PairRadiusM <= 10000) {
		return w, invalid("pair_radius_m must be 1 to 10000")
	}
	if q.Grain != "" && !slices.Contains(grains, q.Grain) {
		return w, invalid("unsupported grain")
	}
	if q.SpatialPredicate != "" {
		if !slices.Contains(Predicates(), q.SpatialPredicate) || q.PairRadiusM != 0 {
			return w, invalid("choose one supported spatial_predicate without pair_radius_m")
		}
	} else if q.IncludeIntersection {
		return w, invalid("include_intersection requires spatial_predicate")
	}
	if q.assignMunicipality() {
		if len(q.TerritoryTableIDs) > 16 || q.PairRadiusM != 0 || q.SpatialPredicate != "" {
			return w, invalid("use 1 to 16 boundary tables for municipal assignment without a pair radius or spatial predicate")
		}
	} else if q.TerritoryCode != "" || len(q.TerritoryTableIDs) != 0 {
		if _, ok := timeDigits(q.TerritoryCode, 6, 6); !ok || len(q.TerritoryTableIDs) < 1 || len(q.TerritoryTableIDs) > 16 {
			return w, invalid("provide a six-digit territory_code and 1 to 16 territory_table_ids together")
		}
		if q.PairRadiusM == 0 && q.SpatialPredicate == "" {
			return w, invalid("a territory filter requires pair_radius_m or spatial_predicate")
		}
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Limit < 1 || q.Limit > 20 || q.Offset < 0 || int64(q.Offset) > 100000000000000 {
		return w, invalid("invalid result pagination")
	}
	if len(q.Left.MatchFields) != len(q.Right.MatchFields) || len(q.Left.MatchFields) > 4 {
		return w, invalid("supply the same number of match_fields on both sides, up to four")
	}
	for _, in := range []Input{q.Left, q.Right} {
		if in.SourceTimezone != "" && len(in.TimeFields) == 0 {
			return w, invalid("source_timezone requires explicit time_fields")
		}
		if q.assignMunicipality() && (in.CRS != "" && len(in.SpaceFields) == 0 || len(in.SpaceFields) > 0 && in.MunicipalityField != "") {
			return w, invalid("select either municipality_field or space_fields for municipal assignment. A CRS requires space_fields")
		}
		if q.PairRadiusM == 0 && q.SpatialPredicate == "" && !q.assignMunicipality() && (len(in.SpaceFields) > 0 || in.CRS != "") || q.Grain == "" && len(in.TimeFields) > 0 || !q.SameMunicipality && in.MunicipalityField != "" {
			return w, invalid("field selection requires the corresponding join predicate")
		}
	}
	if q.UniquePairs {
		l, r := q.Left, q.Right
		l.Columns, r.Columns = nil, nil
		if !reflect.DeepEqual(l, r) || !slices.Contains([]string{"", "intersects", "touches", "overlaps", "boundary_intersects"}, q.SpatialPredicate) {
			return w, invalid("unique_pairs requires the same input and symmetric predicates")
		}
	} else {
		if q.Left.SampleID != "" && q.Left.SampleID == q.Right.SampleID {
			return w, invalid("use unique_pairs for one sample on both sides")
		}
		if slices.ContainsFunc(q.Left.files(), func(id string) bool { return slices.Contains(q.Right.files(), id) }) {
			return w, invalid("use unique_pairs for one table on both sides")
		}
		for _, id := range q.Left.CaptureIDs {
			if slices.Contains(q.Right.CaptureIDs, id) {
				return w, invalid("use distinct pages or unique_pairs")
			}
		}
	}
	loc, err := zone(q.Timezone)
	if err != nil {
		return w, err
	}
	w.loc = loc
	if q.Grain != "" {
		q.Timezone = loc.String()
	} else if q.Timezone != "" {
		return w, invalid("timezone requires grain")
	}
	if q.Start == "" && q.End == "" {
		return w, nil
	}
	if q.Start == "" || q.End == "" || q.Grain == "" {
		return w, invalid("provide start, end and grain together")
	}
	for _, b := range []struct {
		s   string
		dst *time.Time
	}{{q.Start, &w.start}, {q.End, &w.end}} {
		d, err := parseBucket(b.s, q.Grain, loc)
		if q.Grain == "hour" {
			v, ok := timeLabel(b.s)
			if !ok || !v.offset || !v.t.Equal(d) || d.In(loc).Minute() != 0 {
				return w, invalid("use an explicit offset and a whole hour boundary in the analysis timezone")
			}
		}
		if err != nil || d.Year() == 0 || d.Minute() != 0 || d.Second() != 0 || d.Nanosecond() != 0 {
			return w, invalid("use whole bucket boundaries at the selected grain")
		}
		*b.dst = d.In(loc)
	}
	if !w.start.Before(w.end) {
		return w, invalid("end must follow start")
	}
	return w, nil
}

type keyed struct {
	area         *area
	extra        [4]string
	index        int
	point        Point
	bucket, code string
}

func (s Side) key(r Row, q Request, w window, source *time.Location, fields []string) (keyed, string) {
	var k keyed
	// A JSON-stat cube can have valid dimensions but no published
	// observation in a cell. In particular, suppressed cells must not be
	// treated as zero-valued measurements. Keep the original row offsets.
	if s.Scope.missingCell(r) {
		return k, "missing_value"
	}
	var reason string
	if s.Space != nil {
		if isArea(s.Space) {
			k.area, reason = parseArea(r, *s.Space)
		} else {
			k.point, reason = parseSpace(r, *s.Space)
		}
		if reason != "" {
			return k, reason + "_space"
		}
	}
	if s.Municipality != nil {
		k.code, reason = parseMunicipality(r, *s.Municipality)
		if reason != "" {
			return k, reason + "_municipality"
		}
	}
	if s.Time != nil {
		if s.Scope.History != nil && s.Scope.DatasetID == "375x-2wzk" && slices.Equal(s.Time.Fields, []string{"any"}) && isYearRange(timeText(r["any"])) {
			return k, "interval_time"
		}
		v, why := s.Scope.stamp(r, *s.Time, source)
		if why != "" {
			return k, why + "_time"
		}
		// Publisher placeholders refer to a calendar date in source time.
		if len(w.suspectDates) > 0 && slices.Contains(w.suspectDates, v.At.Format(time.DateOnly)) {
			return k, "suspect_time"
		}
		if s.Scope.SampleID != "" && len(w.rejectDates) > 0 && slices.Contains(w.rejectDates, v.At.Format(time.DateOnly)) {
			return k, "placeholder_time"
		}
		if why := k.setBucket(v, q, w, source); why != "" {
			return k, why
		}
	}
	why := k.setKeys(r, fields)
	return k, why
}
func (k *keyed) setBucket(v Stamp, q Request, w window, source *time.Location) string {
	if v.Grain == "hour" {
		v.At = v.At.In(w.loc)
	} else if source != w.loc {
		v.At = time.Date(v.At.Year(), v.At.Month(), v.At.Day(), 0, 0, 0, 0, w.loc)
	}
	if q.Start != "" && (v.At.Before(w.start) || !v.At.Before(w.end)) {
		return "outside_window"
	}
	if q.Grain == "hour" {
		// Preserve the offset in both occurrences of a repeated local hour.
		v.At = v.At.Truncate(time.Hour)
	}
	k.bucket = formatBucket(v.At, q.Grain)
	return ""
}
func (k *keyed) setKeys(r Row, fields []string) string {
	for i, f := range fields {
		cell := r[f]
		switch v := cell.(type) {
		case nil:
			return "missing_key"
		case string:
			if strings.TrimSpace(v) == "" {
				return "missing_key"
			}
		case int, int64, float64, json.Number, bool:
		default:
			return "invalid_key"
		}
		raw, err := json.Marshal(cell)
		if err != nil || len(raw) > 512 {
			return "invalid_key"
		}
		k.extra[i] = string(raw)
	}
	return ""
}

func prepare(ctx context.Context, t table, in Input, q Request, w window) (Side, []keyed, error) {
	s := Side{Scope: t.scope, Excluded: map[string]int{}}
	if len(q.TerritoryTableIDs) != 0 && w.territories == nil {
		return s, nil, invalid("territory filter requires verified boundary tables")
	}
	if q.RequireComplete && !s.Scope.Complete {
		return s, nil, fail("partial_query", "require_complete needs every page from offset zero for both queries")
	}
	if err := checkColumns(t.fields, in.MatchFields); err != nil {
		return s, nil, err
	}
	if err := checkColumns(t.fields, in.Columns); err != nil {
		return s, nil, err
	}
	var err error
	if q.assignMunicipality() {
		if err := s.selectMunicipalitySource(t, in); err != nil {
			return s, nil, err
		}
	} else if q.PairRadiusM != 0 || q.SpatialPredicate != "" {
		axis := spatialAxis(t)
		s.Space, err = pick(t, axis, in.SpaceFields, in.CRS, "space")
		if q.PairRadiusM != 0 && isArea(s.Space) {
			return s, nil, invalid("use spatial_predicate for polygons")
		}
		if err != nil {
			return s, nil, err
		}
	}
	if q.SameMunicipality && !q.assignMunicipality() {
		var names []string
		if in.MunicipalityField != "" {
			names = []string{in.MunicipalityField}
		}
		s.Municipality, err = pick(t, municipalityAxis(t), names, "", "municipality")
		if err != nil {
			return s, nil, err
		}
	}
	source := w.loc
	if in.SourceTimezone != "" {
		source, err = zone(in.SourceTimezone)
		if err != nil {
			return s, nil, err
		}
	}
	if q.Grain != "" {
		s.Time, err = pick(t, temporalAxis(t, source), in.TimeFields, "", "time")
		if err != nil {
			return s, nil, err
		}
		if s.Scope.SampleID != "" {
			review := ReviewFields(s.Scope.Portal, s.Scope.DatasetID, s.Time.Fields)
			w.rejectDates = review.RejectDates
			if q.ExcludeSuspectDates {
				w.suspectDates = review.SuspectDates
			}
		}
		if slices.Index(grains, s.Time.Kind) < slices.Index(grains, q.Grain) {
			return s, nil, fail("insufficient_precision", "cannot join "+s.Time.Kind+" labels at "+q.Grain+" precision")
		}
	}
	keys := make([]keyed, 0, len(t.rows))
	vertices := 0
	for i, r := range t.rows {
		if i%1024 == 0 && ctx.Err() != nil {
			return s, nil, ctx.Err()
		}
		k, reason := s.key(r, q, w, source, in.MatchFields)
		if reason != "" {
			s.Excluded[reason]++
			continue
		}
		if k.area != nil {
			vertices += k.area.vertices
			if vertices > 2000000 {
				return s, nil, fail("budget_exceeded", "more than two million polygon vertices on one side")
			}
		}
		why, err := k.applyTerritory(ctx, q, w)
		if err != nil {
			return s, nil, err
		}
		if why != "" {
			s.Excluded[why]++
			continue
		}
		k.index = i
		keys = append(keys, k)
	}
	s.EligibleRows = len(keys)
	return s, keys, nil
}

func (k *keyed) applyTerritory(ctx context.Context, q Request, w window) (string, error) {
	if q.assignMunicipality() {
		code, why, err := w.territories.resolveMunicipality(ctx, k)
		if err != nil || why != "" {
			return why, err
		}
		k.code = code
	} else if w.territories != nil {
		code, why, err := w.territories.locate(ctx, k)
		if err != nil || why != "" {
			return why, err
		}
		if code != q.TerritoryCode {
			return "outside_territory", nil
		}
	}
	return "", nil
}

func project(r Row, columns []string) Row {
	if len(columns) == 0 {
		return nil
	}
	out := Row{}
	for _, k := range columns {
		out[k] = r[k]
	}
	return out
}

func joinTables(ctx context.Context, l, r table, q Request, w window) (Result, error) {
	return execute(ctx, l, r, q, w, nil)
}

func Join(ctx context.Context, root string, q Request) (Result, error) {
	return run(ctx, root, q, nil)
}

// Join reuses the immutable boundary snapshot for a batch. Callers must
// supply the same ordered table digests on every request. To check for
// subsequent file changes, reload the index or call package-level Join.
func (t *Territories) Join(ctx context.Context, root string, q Request) (Result, error) {
	if t == nil || len(q.TerritoryTableIDs) == 0 {
		return Result{}, invalid("supply the verified boundary index and its ordered territory_table_ids")
	}
	return runWithIndex(ctx, root, q, nil, t)
}

func run(ctx context.Context, root string, q Request, emit func(Match) error) (Result, error) {
	return runWithIndex(ctx, root, q, emit, nil)
}

func runWithIndex(ctx context.Context, root string, q Request, emit func(Match) error, t *Territories) (Result, error) {
	w, err := q.validate()
	if err != nil {
		return Result{}, err
	}
	if len(q.TerritoryTableIDs) != 0 {
		if t == nil {
			t, err = LoadTerritories(ctx, root, q.TerritoryTableIDs)
			if err != nil {
				return Result{}, err
			}
		}
		if err := w.useTerritories(q, t); err != nil {
			return Result{}, err
		}
	}
	if q.DiskIndex {
		return diskJoin(ctx, root, q, w, emit)
	}
	if q.StreamLeft {
		return streamIndexed(ctx, root, q, w, emit)
	}
	if out, ok, err := streamEquality(ctx, root, q, emit); ok {
		return out, err
	}
	budget := byteLimit
	l, err := loadSide(ctx, root, q.Left, &budget)
	if err != nil {
		return Result{}, err
	}
	r := l
	if !q.UniquePairs {
		r, err = loadSide(ctx, root, q.Right, &budget)
		if err != nil {
			return Result{}, err
		}
	}
	if !q.UniquePairs && overlappingHistory(l.scope, r.scope) {
		return Result{}, invalid("a history and its source can share native rows")
	}
	return execute(ctx, l, r, q, w, emit)
}
