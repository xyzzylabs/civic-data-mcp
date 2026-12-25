// Package analytics computes bounded descriptive statistics on pinned tables.
package analytics

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func Tools() []module.Tool {
	return []module.Tool{
		tool("analyze_table", "Summarize one numeric field by exact keys. Compute type-7 percentiles, sample standard deviation and optional paired Pearson correlation on pinned CSV or Parquet.", Analyze),
		tool("pivot_table", "Pivot a pinned table by two categorical fields, with counts, means, additive totals, row shares or rates. Missing cells remain null.", Pivot),
		tool("compare_groups", "Compare disjoint territories, time windows or categories. Return differences and percent changes by common group keys on verified table data.", Compare),
		tool("analyze_series", "Summarize pinned table observations by elapsed hour or calendar day, month or year. Compute trend, season profiles, gaps and distributional outliers.", Series),
	}
}

func tool[Q, R any](name, description string, run func(context.Context, string, Q) (R, error)) module.Tool {
	return module.WithContract(name, description, run, module.Contract{Refine: func(s *jsonschema.Schema) {
		s.OneOf = []*jsonschema.Schema{{Required: []string{"table_id"}}, {Required: []string{"table_ids"}}}
		pattern := "^[0-9a-f]{64}$"
		s.Properties["table_id"].Pattern = pattern
		for k, p := range s.Properties {
			switch k {
			case "table_ids", "group_by", "percentiles", "missing_values":
				p.Type, p.Types, p.UniqueItems = "array", nil, true
				lo, hi := 1, 16
				if k == "table_ids" {
					lo = 2
					p.Items.Pattern = pattern
				}
				if k == "group_by" {
					hi = 4
				}
				p.MinItems, p.MaxItems = &lo, &hi
			case "filters", "baseline", "comparison":
				n := 8
				p.Type, p.Types, p.MaxProperties = "object", nil, &n
			case "baseline_window", "comparison_window":
				p.Type, p.Types = "object", nil
			case "metric":
				p.Enum = []any{"rows", "mean", "sum", "rate"}
			case "grain":
				p.Enum = []any{"hour", "day", "month", "year"}
			case "season":
				p.Enum = []any{"hour", "weekday", "month"}
			case "limit":
				lo, hi := 1.0, 20.0
				p.Minimum, p.Maximum = &lo, &hi
			case "offset":
				lo := 0.0
				p.Minimum = &lo
			}
		}
	}})
}

const (
	maxKeys       = 20000
	maxLabelBytes = 256
	maxPeriods    = 20000
	maxSamples    = 5000000
)

type Source struct {
	TableID       string            `json:"table_id,omitempty" jsonschema:"One local CSV or flat Parquet table ID."`
	TableIDs      []string          `json:"table_ids,omitempty" jsonschema:"Two to sixteen ordered partitions with matching pin metadata and columns."`
	Filters       map[string]string `json:"filters,omitempty" jsonschema:"Exact raw field matches applied before analysis."`
	MissingValues []string          `json:"missing_values,omitempty" jsonschema:"Additional publisher numeric sentinels. Match exact text before trimming."`
	Limit         int               `json:"limit,omitempty" jsonschema:"Result rows per page, 1 to 20. Default 20."`
	Offset        int               `json:"offset,omitempty" jsonschema:"Zero-based page offset."`
}

type Audit struct {
	Scope       tables.Scope `json:"scope"`
	Selected    int          `json:"selected_rows"`
	Filtered    int          `json:"filtered_rows"`
	MissingKey  int          `json:"missing_key_rows"`
	InvalidTime int          `json:"invalid_time_rows"`
	Outside     int          `json:"outside_rows"`
}
type Result[Q, R any] struct {
	Version string `json:"version"`
	Request Q      `json:"request"`
	Audit
	Rows         []R            `json:"rows"`
	TotalRows    int            `json:"total_rows"`
	NextOffset   *int           `json:"next_offset,omitempty"`
	Analysis     *SeriesSummary `json:"analysis,omitempty"`
	Note         string         `json:"note"`
	ResultSHA256 string         `json:"result_sha256,omitempty"`
}

func output[Q, R any](s Source, version string, q Q, a Audit, total int, render func(int) R, note string, summary *SeriesSummary) (Result[Q, R], error) {
	out := Result[Q, R]{Version: version, Request: q, Audit: a, TotalRows: total, Rows: []R{}, Analysis: summary, Note: note}
	for i := s.Offset; i < min(total, s.Offset+s.Limit); i++ {
		out.Rows = append(out.Rows, render(i))
	}
	if next := s.Offset + len(out.Rows); next < total {
		out.NextOffset = &next
	}
	b, err := json.Marshal(out)
	if err != nil {
		return Result[Q, R]{}, invalid("undefined numeric result")
	}
	if len(b)+100 > 512<<10 {
		return Result[Q, R]{}, budget("page exceeds 512 KiB. Reduce the limit or projection")
	}
	out.ResultSHA256 = snapshot.Hash(b)
	return out, nil
}

func invalid(msg string) error { return &snapshot.Error{Code: "invalid_request", Message: msg} }
func budget(msg string) error  { return &snapshot.Error{Code: "budget_exceeded", Message: msg} }

// Bind only once to the verified projection. The borrowed row and its
// backing bytes never leave the scan unless a key is explicitly copied.
type binding map[string]int

func (b binding) matches(r []string, m map[string]string) bool {
	for name, target := range m {
		if x := r[b[name]]; x == tables.Null || x != target {
			return false
		}
	}
	return true
}
func (s *Source) scan(ctx context.Context, root string, fields []string, visit func(*Audit, binding, []string) error) (Audit, error) {
	if s.Limit == 0 {
		s.Limit = 20
	}
	if len(s.Filters) > 8 || len(s.MissingValues) > 16 || s.Offset < 0 || s.Offset > maxKeys || s.Limit < 1 || s.Limit > 20 {
		return Audit{}, invalid("invalid filters, missing values or page bounds")
	}
	fields = append(fields, slices.Sorted(maps.Keys(s.Filters))...)
	var audit Audit
	var pos binding
	scope, err := tables.Scan(ctx, root, s.TableID, s.TableIDs, func(names, row []string) error {
		if pos == nil {
			pos = binding{}
			for _, name := range fields {
				idx := slices.Index(names, name)
				if idx < 0 || strings.TrimSpace(name) == "" {
					return invalid("expected visible named columns")
				}
				pos[name] = idx
			}
		}
		if !pos.matches(row, s.Filters) {
			audit.Filtered++
			return nil
		}
		return visit(&audit, pos, row)
	})
	if err != nil {
		return Audit{}, err
	}
	audit.Scope = scope
	return audit, nil
}

func checkGroups(g []string) error {
	if len(g) > 4 {
		return invalid("expected up to four grouping fields")
	}
	for i, v := range g {
		if strings.TrimSpace(v) == "" || slices.Contains(g[:i], v) {
			return invalid("blank or repeated group field")
		}
	}
	return nil
}

func keyOf(b binding, row, group []string) (string, bool, error) {
	var parts [4]string
	for i, name := range group {
		v := row[b[name]]
		if v == tables.Null || strings.TrimSpace(v) == "" {
			return "", false, nil
		}
		if len(v) > maxLabelBytes {
			return "", false, budget("key exceeds 256 bytes")
		}
		parts[i] = v
	}
	return strings.Join(parts[:len(group)], "\x00"), true, nil
}
func labels(k string) []string {
	if k == "" {
		return []string{}
	}
	return strings.Split(k, "\x00")
}

// Limit magnitude and precision before accumulating second moments and
// ratios. Statistics are binary64 and are unsuitable for ledger totals.
type state int

const (
	valid state = iota
	missing
	bad
)

func (s Source) number(text string) (float64, state) {
	if text == tables.Null || slices.Contains(s.MissingValues, text) {
		return 0, missing
	}
	v := strings.TrimSpace(text)
	if v == "" {
		return 0, missing
	}
	if len(v) > 40 {
		return 0, bad
	}
	digits := v
	if digits[0] == '-' || digits[0] == '+' {
		digits = digits[1:]
	}
	a, b, dot := strings.Cut(digits, ".")
	if a == "" || dot && b == "" || len(a)+len(b) > 38 || len(b) > 18 {
		return 0, bad
	}
	for _, piece := range []string{a, b} {
		for i := range len(piece) {
			if piece[i] < '0' || piece[i] > '9' {
				return 0, bad
			}
		}
	}
	x, err := strconv.ParseFloat(v, 64)
	if err != nil || math.Abs(x) > 1e38 {
		return 0, bad
	}
	return x, valid
}

func ref(v float64) *float64 { return &v }

type Counts struct {
	Rows    int `json:"rows"`
	Valid   int `json:"valid"`
	Invalid int `json:"invalid"`
	Missing int `json:"missing"`
	Zeros   int `json:"zeros"`
}

// Compensate for small terms and cancellation when grouping by sums.
type sum struct{ total, correction float64 }

func (s *sum) add(v float64) {
	t := s.total + v
	if math.Abs(s.total) >= math.Abs(v) {
		s.correction += (s.total - t) + v
	} else {
		s.correction += (v - t) + s.total
	}
	s.total = t
}
func (s sum) value() float64 { return s.total + s.correction }
func (c *Counts) add(x float64, kind state) {
	c.Rows++
	switch kind {
	case missing:
		c.Missing++
	case bad:
		c.Invalid++
	default:
		c.Valid++
		if x == 0 {
			c.Zeros++
		}
	}
}
