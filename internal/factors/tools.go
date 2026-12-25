// Package factors screens local time series for associations with changes.
// It performs no prediction, causal attribution or statistical inference.
package factors

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/analytics"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type Input struct {
	TableID       string            `json:"table_id" jsonschema:"Local pinned CSV or flat Parquet table."`
	Time          string            `json:"time" jsonschema:"Exact visible timestamp or calendar field."`
	Value         string            `json:"value,omitempty" jsonschema:"Numeric field for mean or sum. Omit for rows. For candidate means only, omit to screen eligible visible fields."`
	Metric        string            `json:"metric,omitempty" jsonschema:"mean (default), rows or sum. Missing periods remain unknown."`
	Additive      bool              `json:"additive,omitempty" jsonschema:"Required true for sums to confirm compatible units and disjoint rows."`
	Filters       map[string]string `json:"filters,omitempty" jsonschema:"Up to eight exact raw field matches, e.g. a shared area code."`
	MissingValues []string          `json:"missing_values,omitempty" jsonschema:"Up to sixteen additional exact publisher missing tokens."`
}

type Request struct {
	Target     Input   `json:"target" jsonschema:"Series whose consecutive changes will be measured."`
	Candidates []Input `json:"candidates" jsonschema:"One to eight local sources. Do not mix units, clocks or populations within a field."`
	Grain      string  `json:"grain" jsonschema:"hour, day, month or year."`
	Timezone   string  `json:"timezone" jsonschema:"Common calendar and zone of all offset-free timestamps. UTC or Europe/Madrid."`
	Start      string  `json:"start" jsonschema:"Aligned inclusive start for every series."`
	End        string  `json:"end" jsonschema:"Aligned exclusive end for every series."`
	Lags       []int   `json:"lags,omitempty" jsonschema:"One to twelve unique signed period offsets from -168 to 168. Positive means factor leads. Negative values are unranked controls. Default [0]."`
	Basis      string  `json:"basis,omitempty" jsonschema:"Compare target changes with candidate changes (default) or levels."`
	MinPairs   int     `json:"min_pairs,omitempty" jsonschema:"Minimum paired intervals for Pearson r, from 3 to 20000. Default 12."`
	Offset     int     `json:"offset,omitempty"`
	Limit      int     `json:"limit,omitempty" jsonschema:"Results per page, 1 to 20. Default 20."`
}

type Exclusion struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}
type Series struct {
	Field    string `json:"field,omitempty"`
	Valid    int    `json:"valid_rows"`
	Zeros    int    `json:"zero_rows"`
	Invalid  int    `json:"invalid_rows"`
	Missing  int    `json:"missing_rows"`
	Observed int    `json:"observed_periods"`
	Gaps     int    `json:"gap_periods"`
	Changes  int    `json:"adjacent_changes"`
}
type Audit struct {
	Table       tables.TableInfo `json:"table"`
	Filtered    int              `json:"filtered_rows"`
	InvalidTime int              `json:"invalid_time_rows"`
	Outside     int              `json:"outside_rows"`
	Selected    int              `json:"selected_rows"`
	Series      []Series         `json:"series"`
	Excluded    []Exclusion      `json:"excluded_fields,omitempty"`
	SameHost    bool             `json:"same_host_as_target,omitempty" jsonschema:"Target and candidate URLs use the same host. Review common upstream pipelines."`
	Shared      string           `json:"shared_with_target,omitempty" jsonschema:"same_bytes, same_dataset or same_url. Different pins do not prove independence."`
}
type Row struct {
	Candidate   int      `json:"candidate" jsonschema:"Zero-based index into candidates."`
	TableID     string   `json:"table_id"`
	Field       string   `json:"field,omitempty"`
	Metric      string   `json:"metric"`
	Lag         int      `json:"lag"`
	Pairs       int      `json:"pairs"`
	Possible    int      `json:"possible_pairs" jsonschema:"Maximum overlap at this lag before missing values."`
	First       string   `json:"first_target_period,omitempty"`
	Last        string   `json:"last_target_period,omitempty"`
	Correlation *float64 `json:"correlation" jsonschema:"Signed Pearson r on available pairs. Null for constants or too few pairs."`
	Status      string   `json:"status" jsonschema:"ranked, shared_input, negative_lag_control, insufficient_pairs, constant_target or constant_candidate."`
	Rank        *int     `json:"rank" jsonschema:"One-based by descending absolute r for eligible rows only."`
}
type Result struct {
	Version      string   `json:"version"`
	Request      Request  `json:"request"`
	Target       Audit    `json:"target"`
	Candidates   []Audit  `json:"candidates"`
	Periods      int      `json:"periods"`
	TotalRows    int      `json:"total_rows" jsonschema:"All field and lag combinations, including unranked controls."`
	Ranked       int      `json:"ranked"`
	Rows         []Row    `json:"rows"`
	NextOffset   *int     `json:"next_offset,omitempty"`
	Warnings     []string `json:"warnings"`
	ResultSHA256 string   `json:"result_sha256,omitempty"`
}

const (
	maxFields     = 16
	maxCandidates = 8
	maxLags       = 12
	maxRows       = 10000000
	hostNotice    = "One or more candidates share the target URL host. Publication or collection processes may overlap."
)

func invalid(s string) error { return &snapshot.Error{Code: "invalid_request", Message: s} }
func budget(s string) error  { return &snapshot.Error{Code: "budget_exceeded", Message: s} }

func Tools() []module.Tool {
	return []module.Tool{module.WithContract("find_factors", "Screen potential external factors by correlating adjacent changes in a target with changes or levels in pinned candidate tables. Negative lags are controls. Exploratory only. No causal inference.", Find, module.Contract{Refine: refine})}
}

func refine(s *jsonschema.Schema) {
	p := s.Properties
	p["grain"].Enum = []any{"hour", "day", "month", "year"}
	p["timezone"].Enum = []any{"UTC", "Europe/Madrid"}
	p["basis"].Enum = []any{"changes", "levels"}
	for k, n := range map[string]int{"candidates": maxCandidates, "lags": maxLags} {
		a := p[k]
		one := 1
		a.Type, a.Types, a.MinItems, a.MaxItems, a.UniqueItems = "array", nil, &one, &n, true
	}
	for _, v := range []struct {
		p      *jsonschema.Schema
		lo, hi float64
	}{{p["min_pairs"], 3, 20000}, {p["limit"], 1, 20}, {p["offset"], 0, maxLags * maxFields}, {p["lags"].Items, -168, 168}} {
		v.p.Minimum, v.p.Maximum = &v.lo, &v.hi
	}
	for _, input := range []*jsonschema.Schema{p["target"], p["candidates"].Items} {
		if input.Properties == nil {
			continue
		}
		m := input.Properties
		m["table_id"].Pattern = "^[0-9a-f]{64}$"
		m["metric"].Enum = []any{"mean", "rows", "sum"}
		n := 8
		m["filters"].Type, m["filters"].Types, m["filters"].MaxProperties = "object", nil, &n
		a := m["missing_values"]
		max := 16
		a.Type, a.Types, a.MaxItems, a.UniqueItems = "array", nil, &max, true
	}
}

func (in *Input) validate(target bool) error {
	if !snapshot.DigestPattern.MatchString(in.TableID) || strings.TrimSpace(in.Time) == "" || len(in.Filters) > 8 || len(in.MissingValues) > 16 {
		return invalid("invalid series fields or limits")
	}
	if len(in.Filters) == 0 {
		in.Filters = nil
	}
	if in.Metric == "" {
		in.Metric = "mean"
	}
	if in.Value != "" && (in.Value == in.Time || strings.TrimSpace(in.Value) == "") {
		return invalid("choose a separate numeric field")
	}
	for k := range in.Filters {
		if strings.TrimSpace(k) == "" {
			return invalid("blank filter field")
		}
	}
	for i, v := range in.MissingValues {
		if slices.Contains(in.MissingValues[:i], v) {
			return invalid("duplicate missing token")
		}
	}
	switch in.Metric {
	case "rows":
		if in.Value != "" || in.Additive || len(in.MissingValues) > 0 {
			return invalid("rows counts selected records without a value, missing tokens or additive flag")
		}
	case "mean":
		if in.Additive || target && in.Value == "" {
			return invalid("target mean needs a numeric value. Omit additive for means")
		}
	case "sum":
		if !in.Additive || in.Value == "" {
			return invalid("sum requires a numeric value and additive=true")
		}
	default:
		return invalid("expected mean, sum or rows")
	}
	return nil
}

func (q *Request) normalize() error {
	if len(q.Candidates) < 1 || len(q.Candidates) > maxCandidates || len(q.Lags) > maxLags || q.Timezone == "" {
		return invalid("provide timezone, 1 to 8 candidates and at most 12 lags")
	}
	if len(q.Lags) == 0 {
		q.Lags = []int{0}
	}
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.MinPairs == 0 {
		q.MinPairs = 12
	}
	if q.Basis == "" {
		q.Basis = "changes"
	}
	if q.Limit < 1 || q.Limit > 20 || q.Offset < 0 || q.Offset > maxLags*maxFields || q.MinPairs < 3 || q.MinPairs > 20000 || (q.Basis != "changes" && q.Basis != "levels") {
		return invalid("invalid page, min_pairs or basis")
	}
	for i, lag := range q.Lags {
		if lag < -168 || lag > 168 || slices.Contains(q.Lags[:i], lag) {
			return invalid("lags must be unique and within 168 periods")
		}
	}
	if err := q.Target.validate(true); err != nil {
		return err
	}
	q.Candidates = slices.Clone(q.Candidates)
	for i := range q.Candidates {
		if err := q.Candidates[i].validate(false); err != nil {
			return err
		}
	}
	return nil
}

func Find(ctx context.Context, root string, q Request) (Result, error) {
	if err := q.normalize(); err != nil {
		return Result{}, err
	}
	grid, err := analytics.NewPeriodGrid(q.Grain, q.Timezone, q.Start, q.End)
	if err != nil {
		return Result{}, err
	}
	if grid.Len() < 2 {
		return Result{}, invalid("need at least two periods for a change")
	}
	out := Result{Version: "factor-screen-v1", Request: q, Periods: grid.Len(), Rows: []Row{}, Warnings: []string{
		"Exploratory correlations are not causal evidence. Autocorrelation, sampling schedules, seasonality and omitted variables can create associations.",
		"Ranking searches fields and lags without multiple-testing adjustment. Review pair counts and coverage. Different rows can use different intervals.",
		"Changes use adjacent observed periods only. An absent period is unknown. A period containing rows may still be incomplete.",
		"Check units, geography, time conventions and lineage. Numeric detection cannot establish measurement semantics. Distinct pins do not prove independence.",
	}}
	state := scanState{grid: grid, seen: map[string]bool{}}
	target, err := state.scan(ctx, root, q.Target)
	if err != nil {
		return Result{}, err
	}
	out.Target = target.audit
	var rows []Row
	for i, in := range q.Candidates {
		c, err := state.scan(ctx, root, in)
		if err != nil {
			return Result{}, err
		}
		c.audit.Shared = shared(out.Target.Table.Pin, c.audit.Table.Pin)
		c.audit.SameHost = sameHost(out.Target.Table.Pin, c.audit.Table.Pin)
		if c.audit.SameHost && !slices.Contains(out.Warnings, hostNotice) {
			out.Warnings = append(out.Warnings, hostNotice)
		}
		out.Candidates = append(out.Candidates, c.audit)
		for _, field := range c.fields {
			for _, lag := range q.Lags {
				if err := ctx.Err(); err != nil {
					return Result{}, err
				}
				row := associate(grid, target.fields[0], field, lag, q.Basis, q.MinPairs, c.audit.Shared != "")
				row.Candidate, row.TableID, row.Metric, row.Field = i, in.TableID, in.Metric, field.name
				rows = append(rows, row)
			}
		}
	}
	rank(rows)
	for i := range rows {
		if rows[i].Rank != nil {
			out.Ranked++
		}
	}
	out.TotalRows = len(rows)
	end := min(len(rows), q.Offset+q.Limit)
	if q.Offset < end {
		out.Rows = rows[q.Offset:end]
	}
	if end < len(rows) {
		out.NextOffset = &end
	}
	b, err := json.Marshal(out)
	if err != nil {
		return Result{}, invalid("nonfinite association")
	}
	if len(b)+100 > 512<<10 {
		return Result{}, budget("response exceeds 512 KiB. Reduce inputs or page size")
	}
	out.ResultSHA256 = snapshot.Hash(b)
	return out, nil
}
