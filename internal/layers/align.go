// Package layers aligns independently aggregated sources without multiplying rows.
package layers

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

const zone = "Europe/Madrid"

type Request struct {
	IDs        []string `json:"snapshot_ids" jsonschema:"One to fourteen distinct local IDs in output order. Include all reference tables explicitly."`
	Grain      string   `json:"grain" jsonschema:"hour, day, month, year or snapshot for spatial inventory only"`
	Start      string   `json:"start,omitempty" jsonschema:"Inclusive Europe/Madrid boundary with RFC3339 offset"`
	End        string   `json:"end,omitempty" jsonschema:"Exclusive Europe/Madrid boundary with RFC3339 offset"`
	Timezone   string   `json:"timezone,omitempty"`
	Lat        float64  `json:"lat,omitempty"`
	Lon        float64  `json:"lon,omitempty"`
	Radius     float64  `json:"radius_m,omitempty" jsonschema:"Inclusive WGS84 circle in metres, 1 to 10000"`
	PairRadius float64  `json:"pair_radius_m,omitempty" jsonschema:"Also enumerate proximity across municipal point layers within 1 to 10000 metres. Independent of temporal totals."`
	District   string   `json:"district,omitempty" jsonschema:"Two-digit code. Requires district boundaries instead of a circle."`
	Clock      string   `json:"road_clock,omitempty" jsonschema:"Pass Europe/Madrid to interpret unzoned traffic and travel labels"`
	Station    string   `json:"weather_station,omitempty" jsonschema:"One XEMA station in the selected release. Port weather uses Dispensari."`
	Context    bool     `json:"include_context,omitempty" jsonschema:"Allow time-only sources outside the spatial filter as explicitly labelled context"`
	Where      []Filter `json:"where,omitempty" jsonschema:"Literal equals filters for native observations or municipal schools, e.g. contaminant or codi_centre"`
	Limit      int      `json:"limit,omitempty"`
	Cursor     string   `json:"cursor,omitempty"`
}
type Filter struct {
	Layer  int    `json:"layer" jsonschema:"Zero-based index into snapshot_ids"`
	Column string `json:"column"`
	Equals string `json:"equals"`
}
type Extent struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

type Cell struct {
	Ranges  map[string]Extent `json:"ranges,omitempty"`
	Records int               `json:"records"`
	Metrics map[string]int64  `json:"metrics,omitempty"`
}

// Preserve native extrema without averaging across stations or adding dB values.
func (c *Cell) observe(key string, value float64) {
	if c.Ranges == nil {
		c.Ranges = map[string]Extent{}
	}
	e, ok := c.Ranges[key]
	if !ok {
		e = Extent{value, value}
	} else {
		e.Min = min(e.Min, value)
		e.Max = max(e.Max, value)
	}
	c.Ranges[key] = e
}

func (c *Cell) add(name string, v int64) {
	if c.Metrics == nil {
		c.Metrics = map[string]int64{}
	}
	c.Metrics[name] += v
}

type Interval struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Value Cell   `json:"value"`
}
type Layer struct {
	ReferenceKeys []string   `json:"reference_keys,omitempty"`
	ID            string     `json:"snapshot_id"`
	Dataset       string     `json:"dataset_id"`
	Kind          string     `json:"kind"`
	Grain         string     `json:"source_grain"`
	Scope         string     `json:"scope"`
	Rule          string     `json:"rule"`
	Summary       Cell       `json:"window"`
	Filtered      int        `json:"filtered"`
	Undated       int        `json:"undated"`
	OutOfTime     int        `json:"outside_window"`
	Unlocated     int        `json:"unlocated"`
	Outside       int        `json:"outside_area"`
	NoKey         int        `json:"unmatched_key"`
	Context       []Interval `json:"coarser_intervals,omitempty"`
}
type Row struct {
	Start        string   `json:"start"`
	End          string   `json:"end"`
	Cells        []*Cell  `json:"cells"`
	PairedAirIDs []string `json:"paired_air_ids,omitempty"`
}
type Result struct {
	Version       string         `json:"version"`
	EvidenceID    string         `json:"evidence_id"`
	Request       Request        `json:"request"`
	Rules         []string       `json:"rules"`
	Layers        []Layer        `json:"layers"`
	Buckets       int            `json:"buckets"`
	Joint         int            `json:"joint_buckets"`
	Rows          []Row          `json:"rows"`
	Next          string         `json:"next_cursor"`
	City          string         `json:"city,omitempty"`
	JointComplete *int           `json:"joint_with_complete_weather,omitempty"`
	Pairs         []SpatialPairs `json:"spatial_pairs,omitempty"`
}

type source struct {
	snapshot.Snapshot
	kind, grain, year string
	columns           []string
}
type run struct {
	q       Request
	root    string
	area    Area
	loc     *time.Location
	edges   []time.Time
	sources []source
	refs    map[string]int
	data    references
	out     Result
	pos     int
}

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }
func invalid(s string) error         { return fail("invalid_request", s) }
func incompatible(s string) error    { return fail("incompatible_snapshots", s) }

func capability(m snapshot.Manifest) (string, string) {
	if weather.IsPower(m) {
		return "power", "hour"
	}
	if m.Profile != nil {
		return municipalCapability(m)
	}
	switch m.Transform {
	case snapshot.Transform, snapshot.LevelTransform, snapshot.EnergyTransform:
		return "noise", "hour"
	case equipment.Version:
		return "equipment", ""
	case bicing.StatusVersion:
		return "bicing", "hour"
	case bicing.LocationVersion:
		return "positions", ""
	case weather.Version:
		return "xema", "hour"
	case weather.PortVersion:
		return "dispensari", "hour"
	case weather.DailyVersion:
		return "daily", "day"
	case tabular.Version:
		k := strings.TrimSuffix(strings.TrimPrefix(m.Parser, "native-"), "/v1")
		if Grain(k) != "" || slices.Contains([]string{"road-map", "gauge-sites", "districts", "stations", "variables"}, k) {
			return k, Grain(k)
		}
	}
	return "", ""
}
func Supported(m snapshot.Manifest) bool { k, _ := capability(m); return k != "" }

var grains = []string{"hour", "day", "month", "year"}

func floor(t time.Time, g string) time.Time {
	y, m, d := t.Date()
	switch g {
	case "hour":
		return t.Truncate(time.Hour)
	case "year":
		m = 1
		d = 1
	case "month":
		d = 1
	}
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}
func next(t time.Time, g string) time.Time {
	switch g {
	case "hour":
		return t.Add(time.Hour)
	case "day":
		return t.AddDate(0, 0, 1)
	case "month":
		return t.AddDate(0, 1, 0)
	}
	return t.AddDate(1, 0, 0)
}
func stamp(t time.Time) string { return t.Format(time.RFC3339) }
func (r *run) validate() error {
	q := &r.q
	if len(q.IDs) == 0 || len(q.IDs) > 14 || len(q.Where) > 6 {
		return invalid("supply 1 to 14 snapshots and up to 6 filters")
	}
	for i, id := range q.IDs {
		if !snapshot.DigestPattern.MatchString(id) || slices.Contains(q.IDs[:i], id) {
			return invalid("expected distinct snapshot IDs")
		}
	}
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.Limit < 1 || q.Limit > 20 {
		return invalid("limit must be 1 through 20")
	}
	if q.Lat != 0 || q.Lon != 0 || q.Radius != 0 {
		if !(RegionalPoint(q.Lat, q.Lon) && q.Radius >= 1 && q.Radius <= 10000) || q.District != "" {
			return invalid("supply one lat/lon/radius_m circle in the supported region or a Barcelona district")
		}
	}
	if q.PairRadius != 0 && (!(q.PairRadius >= 1 && q.PairRadius <= 10000) || q.District != "") {
		return invalid("pair_radius_m requires 1 to 10000 metres and no district")
	}
	if q.District != "" {
		n, e := strconv.Atoi(q.District)
		if e != nil || n < 1 || n > 10 || q.District != fmt.Sprintf("%02d", n) {
			return invalid("district must be 01 to 10")
		}
	}
	r.area = Area{Lat: q.Lat, Lon: q.Lon, Radius: q.Radius, District: q.District}
	if q.Timezone == "" {
		q.Timezone = zone
	}
	if q.Timezone != zone || q.Clock != "" && q.Clock != zone {
		return invalid("expected Europe/Madrid")
	}
	if q.Grain == "snapshot" {
		if (!r.area.Active() && q.PairRadius == 0) || q.Start != "" || q.End != "" || q.Cursor != "" || q.Clock != "" {
			return invalid("snapshot inventory needs an area or proximity radius and no time arguments")
		}
	} else {
		if !slices.Contains(grains, q.Grain) {
			return invalid("choose hour, day, month, year or snapshot")
		}
		parse := func(s string) (time.Time, bool) {
			t, err := time.Parse(time.RFC3339, s)
			t = t.In(r.loc)
			return t, err == nil && t.Year() >= 2000 && t.Year() <= 2100 && stamp(t) == s && floor(t, q.Grain).Equal(t)
		}
		a, ok := parse(q.Start)
		b, valid := parse(q.End)
		if !ok || !valid || !a.Before(b) {
			return invalid("use increasing Europe/Madrid RFC3339 boundaries aligned to the requested grain")
		}
		if b.After(a.AddDate(2, 0, 0)) {
			return fail("budget_exceeded", "at most two calendar years")
		}
		for t := a; !t.After(b); t = next(t, q.Grain) {
			if len(r.edges) > 800 {
				return fail("budget_exceeded", "at most 800 buckets")
			}
			r.edges = append(r.edges, t)
		}
		r.out.Buckets = len(r.edges) - 1
	}
	base := *q
	base.Cursor = ""
	raw, _ := json.Marshal(base)
	if len(raw) > 1316 {
		return fail("budget_exceeded", "normalized join exceeds 1316 bytes excluding cursor")
	}
	token := func(i int) string { return fmt.Sprintf("%d.%s", i, snapshot.Hash(fmt.Appendf(raw, "/%d", i))) }
	if q.Cursor != "" {
		s, _, _ := strings.Cut(q.Cursor, ".")
		n, e := strconv.Atoi(s)
		if e != nil || n <= 0 || n >= r.out.Buckets || n%q.Limit != 0 || token(n) != q.Cursor {
			return invalid("invalid join cursor")
		}
		r.pos = n
	}
	if n := r.pos + q.Limit; n < r.out.Buckets {
		r.out.Next = token(n)
	}
	return nil
}

func (r *run) has(kind string) bool { _, ok := r.refs[kind]; return ok }
func (r *run) load() error {
	var bytes int64
	for i, id := range r.q.IDs {
		m, index, err := snapshot.LoadIndex(r.root, id)
		if err != nil {
			return err
		}
		k, g := capability(m)
		// Native Barcelona inputs have no profile. Use the same city scope for
		// their explicit POWER counterpart without changing old receipt bytes.
		city := ""
		if m.Profile != nil && !(k == "power" && m.Profile.City == "barcelona") {
			city = m.Profile.City
		}
		if i > 0 && city != r.out.City {
			return incompatible("select snapshots from one city only")
		}
		r.out.City = city
		if k == "" {
			return fail("unsupported_edition", "metadata or unsupported source has no observation join")
		}
		if i > 0 && r.sources[0].Source.Input.Synthetic != m.Input.Synthetic {
			return incompatible("mixed synthetic and publisher inputs")
		}
		bytes += m.Bytes
		if bytes > 384<<20 {
			return fail("budget_exceeded", "source bytes exceed 384 MiB")
		}
		s := source{Snapshot: snapshot.Snapshot{ID: id, Source: m}, kind: k, grain: g}
		if m.Transform == tabular.Version {
			idx, e := tabular.Decode(m, index)
			if e != nil {
				return e
			}
			if (m.Profile == nil && idx.Kind != k) || (m.Profile != nil && idx.Kind != "pack-table") {
				return fail("schema_changed", "parser and table kind disagree")
			}
			s.columns, s.year = idx.Columns, idx.Year
		}
		if (g == "" || city != "" || k == "power") && r.has(k) {
			return incompatible("choose just one reference or municipal release per kind")
		}
		if city == "" && r.q.Grain == "snapshot" && !slices.Contains([]string{"road-map", "gauge-sites", "districts", "stations", "agenda", "culture", "auditoriums"}, k) {
			return incompatible("snapshot inventory supports only native geometries and points")
		}
		if k == "traffic" || k == "travel" {
			if r.q.Clock != zone {
				return invalid("pass road_clock Europe/Madrid to assume local road timestamps")
			}
		}
		if m.DeclaredMonth != "" && r.q.Grain != "snapshot" && k != "culture" {
			a, b, e := snapshot.Month(m.DeclaredMonth, zone)
			if e != nil {
				return e
			}
			if !r.overlap(a, b) {
				return fail("outside_coverage", "a selected monthly edition does not overlap this window")
			}
		}
		if city == "" && s.year != "" && r.q.Grain != "snapshot" && !slices.Contains([]string{"culture", "festivals", "festivities"}, k) {
			a, err := time.ParseInLocation("2006", s.year, r.loc)
			if err != nil || !r.overlap(a, a.AddDate(1, 0, 0)) {
				return fail("outside_coverage", "a selected annual edition does not overlap this window")
			}
		}
		r.refs[k] = i
		r.sources = append(r.sources, s)
	}
	if r.has("power") {
		kinds := make([]string, len(r.sources))
		for i, s := range r.sources {
			kinds[i] = s.kind
		}
		if err := ValidatePowerScope(r.q, kinds); err != nil {
			return err
		}
	}
	if r.out.City != "" {
		if err := r.validateMunicipal(); err != nil {
			return err
		}
	} else if r.q.PairRadius != 0 || r.q.Radius != 0 && !(r.q.Lat >= 41.3 && r.q.Lat <= 41.48 && r.q.Lon >= 2.05 && r.q.Lon <= 2.25) {
		return invalid("use a Barcelona circle and omit pair_radius_m for Barcelona sources")
	}
	if r.q.District != "" && !r.has("districts") {
		return incompatible("supply district polygons")
	}
	if r.out.City == "" && ((r.has("xema") || r.has("daily")) != (r.q.Station != "") || r.q.Station != "" && !weather.ValidStation(r.q.Station)) {
		return invalid("select D5, X4 or X8 with XEMA or daily weather")
	}
	if r.q.Clock != "" && !r.has("traffic") && !r.has("travel") {
		return invalid("road_clock requires road observations")
	}
	for _, f := range r.q.Where {
		if f.Layer < 0 || f.Layer >= len(r.sources) {
			return invalid("filter layer out of range")
		}
		s := r.sources[f.Layer]
		if s.grain == "" && s.kind != "schools" || !slices.Contains(s.columns, f.Column) {
			return invalid("filter needs a native observation or school column")
		}
	}
	return nil
}

func (r *run) overlap(a, b time.Time) bool {
	return a.Before(r.edges[len(r.edges)-1]) && b.After(r.edges[0])
}

type accumulator struct {
	*Layer
	*run
	cells     []*Cell
	coarse    bool
	intervals map[int64]int
}

func (a *accumulator) record(start, end time.Time, measure func(*Cell)) {
	if !a.overlap(start, end) {
		a.OutOfTime++
		return
	}
	emit := func(c *Cell) {
		c.Records++
		if measure != nil {
			measure(c)
		}
	}
	emit(&a.Summary)
	if a.coarse {
		if start.Before(a.edges[0]) {
			start = a.edges[0]
		}
		if end.After(a.edges[len(a.edges)-1]) {
			end = a.edges[len(a.edges)-1]
		}
		for t := floor(start, a.Grain); t.Before(end); t = next(t, a.Grain) {
			n := next(t, a.Grain)
			if !a.overlap(t, n) {
				continue
			}
			j, ok := a.intervals[t.Unix()]
			if !ok {
				j = len(a.Context)
				a.intervals[t.Unix()] = j
				a.Context = append(a.Context, Interval{Start: stamp(t), End: stamp(n)})
			}
			emit(&a.Context[j].Value)
		}
		return
	}
	edges := a.edges
	i := sort.Search(len(edges)-1, func(i int) bool { return edges[i+1].After(start) })
	for ; i < len(a.cells) && edges[i].Before(end); i++ {
		emit(a.cells[i])
	}
}

func Join(root string, q Request) (Result, []snapshot.Snapshot, error) {
	var empty Result
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return empty, nil, fail("timezone_unavailable", "Europe/Madrid unavailable")
	}
	r := run{root: root, q: q, refs: map[string]int{}, loc: loc}
	if err = r.validate(); err != nil {
		return empty, nil, err
	}
	if err = r.load(); err != nil {
		return empty, nil, err
	}
	if err = r.references(); err != nil {
		return empty, nil, err
	}
	v := &r.out
	v.Version = "join_sources/v1"
	v.Request = r.q
	v.Rules = []string{
		"Europe/Madrid [start,end). Cells follow snapshot_ids. Null cells are static references or coarser context, never imputed observations.",
		"Aggregate each layer before joining. Count each matching record once per overlapping bucket and once in the window. Counts across buckets may overlap.",
		"Joint buckets require records in every aligned layer. Zero means no matching records in this edition, not a measured zero or complete coverage.",
		"Extrema retain original values within the selected records. Missing metrics do not establish measured zeros.",
	}
	if v.City != "" {
		r.municipalRules()
	} else {
		v.Rules = append(v.Rules, "Time-only context ignores the area. Matching buckets do not establish simultaneity, causation or occurrence of a listed event.")
		if r.area.Active() {
			v.Rules = append(v.Rules, "WGS84. Inclusive local equirectangular distance in metres. Straight road segments. District polygons include their boundaries. Historical geometry applicability is unverified.")
		}
	}
	if r.sources[0].Source.Input.Synthetic {
		v.Rules = append(v.Rules, "Synthetic inputs only.")
	}
	all := make([]Row, v.Buckets)
	for j := range all {
		all[j] = Row{Start: stamp(r.edges[j]), End: stamp(r.edges[j+1]), Cells: make([]*Cell, len(r.sources))}
	}
	var snaps []snapshot.Snapshot
	active := 0
	for i, s := range r.sources {
		snaps = append(snaps, s.Snapshot)
		l := Layer{ID: s.ID, Dataset: s.Source.DatasetID, Kind: s.kind, Grain: s.grain, Scope: "time", Rule: s.Source.Measurement}
		a := accumulator{Layer: &l, run: &r, coarse: slices.Index(grains, s.grain) > slices.Index(grains, q.Grain), intervals: map[int64]int{}}
		if s.grain != "" && !a.coarse && q.Grain != "snapshot" {
			active++
			for j := range all {
				c := &Cell{}
				all[j].Cells[i] = c
				a.cells = append(a.cells, c)
			}
		}
		if s.grain == "" {
			l.Scope = "reference"
			if s.kind == "schools" {
				l.Filtered = r.data.schoolFiltered
				l.Rule += " Static education directory " + s.year + ". No inference of opening days, attendance or historical presence."
			}
			if s.kind == "xema-stations" {
				l.Rule += " Directory includes historical stations. Status is not a measurement."
			}
			if s.kind == "positions" || s.kind == "equipment" {
				l.Rule += " Reference records count IDs in the full monthly index. Location filters apply to the paired observations."
			}
			l.Summary = r.data.stats[i]
			l.ReferenceKeys = r.data.keys[i]
			l.Outside = r.data.outside[i]
			l.Unlocated = r.data.unknown[i]
		} else if s.kind == "air" {
			err = a.municipalAir(i, s)
		} else if s.Source.Transform == tabular.Version {
			err = a.table(i, s)
		} else {
			err = a.series(s)
		}
		if err != nil {
			return empty, nil, err
		}
		sort.Slice(l.Context, func(i, j int) bool { return l.Context[i].Start < l.Context[j].Start })
		v.Layers = append(v.Layers, l)
	}
	if active == 0 && q.Grain != "snapshot" {
		return empty, nil, invalid("choose a coarser grain or a timed source")
	}
	if r.has("power") {
		if v.City == "" {
			v.City = "barcelona"
		}
		v.Rules = append(v.Rules, "NASA POWER is gridded time context for a fixed municipal reference point. It supplies no station, distance or spatial match. It never fills gaps in other sources.", "With POWER, joint_with_complete_weather requires at least one complete hour per selected hourly weather layer in the joint bucket. These may be different hours.")
	}
	if r.has("power") || v.City != "" && r.has("xema") {
		v.JointComplete = new(int)
	}
	for _, row := range all {
		if !slices.ContainsFunc(row.Cells, func(c *Cell) bool { return c != nil && c.Records == 0 }) {
			v.Joint++
			if v.JointComplete != nil && r.completeWeather(row) {
				(*v.JointComplete)++
			}
		}
	}
	if r.q.PairRadius > 0 {
		r.pairSites(all)
	}
	v.Rows = all[r.pos:min(len(all), r.pos+r.q.Limit)]
	return *v, snaps, nil
}

func (r *run) completeWeather(row Row) bool {
	for i, s := range r.sources {
		switch s.kind {
		case "xema", "dispensari", "power":
			if row.Cells[i].Metrics["complete_hours"] == 0 {
				return false
			}
		}
	}
	return true
}
