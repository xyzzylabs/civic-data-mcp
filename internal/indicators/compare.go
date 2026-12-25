package indicators

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

type Selection struct {
	SourceKey string `json:"source_key"`
	Territory string `json:"territory,omitempty" jsonschema:"Exact raw territory key for an operator table. Pack releases use their city automatically."`
	Station   string `json:"station,omitempty" jsonschema:"Station code from list_indicators. Required for a release with multiple stations."`
}
type CompareRequest struct {
	TerritoryTableIDs []string  `json:"territory_table_ids,omitempty" jsonschema:"Verified municipal boundary table IDs for operator tables. Resolve INE5 and six-digit codes before comparing."`
	Indicator         string    `json:"indicator"`
	Baseline          Selection `json:"baseline"`
	Comparison        Selection `json:"comparison"`
	Minimum           int       `json:"min_overlap,omitempty" jsonschema:"Minimum common valid periods, 1 to 20000. Default 1. Partial overlap is always marked."`
}
type Coverage struct {
	Periods   int    `json:"periods"`
	Usable    int    `json:"usable"`
	Missing   int    `json:"missing"`
	SeriesSHA string `json:"series_sha256,omitempty" jsonschema:"For POWER, the paired temperature and precipitation series across the source month."`
}
type Territory struct {
	Definition
	Territory string    `json:"territory"`
	Station   string    `json:"station,omitempty"`
	Coverage  *Coverage `json:"coverage,omitempty"`
}
type Difference struct {
	Indicator           string  `json:"indicator"`
	Unit                string  `json:"unit"`
	Summary             string  `json:"summary"`
	BaselineTerritory   string  `json:"baseline_territory"`
	ComparisonTerritory string  `json:"comparison_territory"`
	Baseline            float64 `json:"baseline"`
	Comparison          float64 `json:"comparison"`
	Difference          float64 `json:"difference"`
	Periods             int     `json:"joint_periods"`
	Partial             bool    `json:"partial"`
}
type Comparison struct {
	Version    string         `json:"version"`
	Status     string         `json:"status" jsonschema:"completed, partial or blocked. Blocked requests never return estimates."`
	Request    CompareRequest `json:"request"`
	Baseline   Territory      `json:"baseline"`
	Comparison Territory      `json:"comparison"`
	Shared     *int           `json:"common_periods,omitempty" jsonschema:"Intersection of the declared calendars."`
	Observed   *int           `json:"joint_periods,omitempty" jsonschema:"Common periods with usable measurements on both sides."`
	First      string         `json:"first_joint_period,omitempty"`
	Last       string         `json:"last_joint_period,omitempty"`
	PeriodsSHA string         `json:"joint_periods_sha256,omitempty"`
	Rows       []Difference   `json:"rows"`
	Issues     []string       `json:"issues"`
	Note       string         `json:"note"`
	Digest     string         `json:"result_sha256,omitempty"`
}
type series struct {
	labels []string
	values map[string]float64
	digest string
}

func (s series) coverage() *Coverage {
	return &Coverage{len(s.labels), len(s.values), len(s.labels) - len(s.values), s.digest}
}
func target(d entry, q Selection) (Territory, error) {
	t := Territory{Definition: d.Definition, Territory: d.City, Station: q.Station}
	if d.mapping != nil {
		if !clean(q.Territory) {
			return t, invalid("provide an exact territory for each table")
		}
		t.Territory = q.Territory
	} else if q.Territory != "" && q.Territory != d.City {
		return t, invalid("unexpected territory for city release")
	}
	if len(d.Stations) == 1 && q.Station == "" {
		t.Station = d.Stations[0]
	}
	if len(d.Stations) > 0 && !slices.Contains(d.Stations, t.Station) || len(d.Stations) == 0 && t.Station != "" {
		return t, invalid("select one station from the release, or omit station for a non-station indicator")
	}
	return t, nil
}

func (e library) compare(ctx context.Context, root string, q CompareRequest) (Comparison, error) {
	all, err := e.load(ctx, root)
	if err != nil {
		return Comparison{}, err
	}
	a, err := find(all, q.Baseline.SourceKey, q.Indicator)
	if err != nil {
		return Comparison{}, err
	}
	b, err := find(all, q.Comparison.SourceKey, q.Indicator)
	if err != nil {
		return Comparison{}, err
	}
	left, err := target(a, q.Baseline)
	if err != nil {
		return Comparison{}, err
	}
	right, err := target(b, q.Comparison)
	if err != nil {
		return Comparison{}, err
	}
	var areas *territoryIndex
	if len(q.TerritoryTableIDs) > 0 {
		if a.mapping == nil || b.mapping == nil || territoryLevel(a.TerritoryLevel) != "municipality" || territoryLevel(b.TerritoryLevel) != "municipality" {
			return Comparison{}, invalid("territory_table_ids require municipal mappings")
		}
		areas, err = loadTerritoryIndex(ctx, root, q.TerritoryTableIDs)
		if err != nil {
			return Comparison{}, err
		}
		for _, side := range []*Territory{&left, &right} {
			side.Territory, err = territoryKey(areas, side.TerritoryLevel, side.Territory)
			if err != nil {
				return Comparison{}, err
			}
		}
	}
	if q.Minimum == 0 {
		q.Minimum = 1
	}
	out := Comparison{Version: "compare_territories/v1", Request: q, Status: "blocked", Baseline: left, Comparison: right, Rows: []Difference{}, Issues: []string{},
		Note: "Difference is comparison minus baseline in canonical units, using only jointly usable periods. A partial sum covers those periods only. No imputation, population adjustment or claim of independent sources. Point and station observations do not represent entire cities."}
	out.Issues = append(out.Issues, differences(a.Definition, b.Definition)...)
	if !a.Installed || !b.Installed {
		out.Issues = append(out.Issues, "installation_required")
	}
	if a.Grain == "edition" && a.Edition != b.Edition {
		out.Issues = append(out.Issues, "edition_differs")
	}
	if left.Territory == right.Territory {
		out.Issues = append(out.Issues, "same_territory")
	}
	if a.Origin == "pack" && a.InputSHA == b.InputSHA {
		out.Issues = append(out.Issues, "shared_input_bytes")
	}
	if (a.Method == weather.Version || a.Method == airMethod) && left.Station != "" && left.Station == right.Station {
		out.Issues = append(out.Issues, "shared_station")
	}
	if len(out.Issues) > 0 {
		return finish(out)
	}
	x, err := readSeries(ctx, root, a, left, areas)
	if err != nil {
		return Comparison{}, err
	}
	y, err := readSeries(ctx, root, b, right, areas)
	if err != nil {
		return Comparison{}, err
	}
	if err = ctx.Err(); err != nil {
		return Comparison{}, err
	}
	return align(out, x, y)
}

func finish(out Comparison) (Comparison, error) {
	raw, err := json.Marshal(out)
	if err != nil {
		return Comparison{}, invalid("invalid numeric result")
	}
	out.Digest = snapshot.Hash(raw)
	return out, nil
}

// Keep the low-order bits when summing many small depths or opposite signs.
type total struct{ sum, correction float64 }

func (t *total) add(x float64) {
	sum := t.sum + x
	if math.Abs(t.sum) >= math.Abs(x) {
		t.correction += (t.sum - sum) + x
	} else {
		t.correction += (x - sum) + t.sum
	}
	t.sum = sum
}

func align(out Comparison, x, y series) (Comparison, error) {
	out.Baseline.Coverage = x.coverage()
	out.Comparison.Coverage = y.coverage()
	if x.digest != "" && x.digest == y.digest {
		out.Issues = append(out.Issues, "identical_model_series")
	}
	var j, shared int
	var left, right total
	calendar := map[string]bool{}
	for _, label := range y.labels {
		calendar[label] = true
	}
	var periods strings.Builder
	for _, label := range x.labels {
		if !calendar[label] {
			continue
		}
		shared++
		vx, ok := x.values[label]
		vy, also := y.values[label]
		if !ok || !also {
			continue
		}
		if j == 0 {
			out.First = label
		}
		out.Last = label
		periods.WriteString(label)
		periods.WriteByte('\n')
		left.add(vx)
		right.add(vy)
		j++
	}
	out.Shared = &shared
	out.Observed = &j
	out.PeriodsSHA = snapshot.Hash([]byte(periods.String()))
	if shared == 0 {
		out.Issues = append(out.Issues, "disjoint_windows")
	} else if j < out.Request.Minimum {
		out.Issues = append(out.Issues, "insufficient_joint_periods")
	}
	if len(out.Issues) > 0 {
		return finish(out)
	}
	a, b := left.sum+left.correction, right.sum+right.correction
	if out.Baseline.Summary == "mean" {
		a /= float64(j)
		b /= float64(j)
	}
	partial := j < len(x.labels) || j < len(y.labels)
	out.Status = "completed"
	if partial {
		out.Status = "partial"
	}
	out.Rows = []Difference{{Indicator: out.Request.Indicator, Unit: out.Baseline.Unit, Summary: out.Baseline.Summary, BaselineTerritory: out.Baseline.Territory, ComparisonTerritory: out.Comparison.Territory, Baseline: a, Comparison: b, Difference: b - a, Periods: j, Partial: partial}}
	return finish(out)
}

func readSeries(ctx context.Context, root string, d entry, t Territory, areas *territoryIndex) (series, error) {
	if err := ctx.Err(); err != nil {
		return series{}, err
	}
	if d.mapping != nil {
		return readTable(ctx, root, *d.mapping, t.Territory, areas)
	}
	if d.Method == airMethod {
		return airSeries(ctx, root, d, t)
	}
	if d.Grain == "edition" {
		return schoolCount(ctx, root, d)
	}
	m, b, err := snapshot.LoadIndex(root, d.SnapshotID)
	if err != nil {
		return series{}, err
	}
	start, end, err := snapshot.Month(d.Month, d.Clock)
	if err != nil {
		return series{}, err
	}
	if m.Timezone != d.Clock || m.Input.SHA256 != d.InputSHA || m.Transform != d.Method {
		return series{}, invalid("source definition mismatch")
	}
	var s series
	var at func(time.Time) weather.Hour
	switch d.Method {
	case weather.Version:
		p, err := weather.Decode(m, b)
		if err != nil {
			return s, err
		}
		at = func(hour time.Time) weather.Hour { return p.At(t.Station, hour) }
	case weather.PortVersion:
		p, err := weather.DecodePort(m, b)
		if err != nil {
			return s, err
		}
		at = p.At
	case weather.PowerVersion:
		p, err := weather.DecodePower(m, b)
		if err != nil {
			return s, err
		}
		s.digest = p.SeriesDigest(0, int(end.Sub(start)/time.Hour))
		at = p.At
	default:
		return s, invalid("unsupported reader")
	}
	s.values = map[string]float64{}
	for hour := start; hour.Before(end); hour = hour.Add(time.Hour) {
		h := at(hour)
		key := hour.UTC().Format(time.RFC3339)
		s.labels = append(s.labels, key)
		n := h.TemperatureC
		if d.Indicator == "precipitation_mm" {
			n = h.PrecipitationMM
		}
		if n != nil {
			s.values[key] = *n
		}
	}
	return s, nil
}

func schoolCount(ctx context.Context, root string, d entry) (series, error) {
	m, index, raw, err := snapshot.LoadSource(root, d.SnapshotID)
	if err != nil {
		return series{}, err
	}
	if m.Profile == nil || m.Input.SHA256 != d.InputSHA || m.Profile.RequiredValues["curs"] != d.Edition {
		return series{}, invalid("school definition mismatch")
	}
	col := slices.Index(m.Profile.Columns, d.SourceField)
	ids := map[string]bool{}
	meta, err := tabular.Visit(m, index, raw, func(row []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if col < 0 || col >= len(row) || !clean(row[col]) || ids[row[col]] {
			return invalid("invalid or duplicate school code")
		}
		ids[row[col]] = true
		if len(ids) > 10000 {
			return fail("budget_exceeded", "school directory too large")
		}
		return nil
	})
	if err != nil {
		return series{}, err
	}
	if len(ids) == 0 || meta.Rows != len(ids) || len(ids) >= 10000 {
		return series{}, invalid("empty, truncated or inconsistent school directory")
	}
	return series{labels: []string{d.Edition}, values: map[string]float64{d.Edition: float64(len(ids))}}, nil
}
