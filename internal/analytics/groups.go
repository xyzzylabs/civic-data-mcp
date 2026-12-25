package analytics

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

func sortedKeys[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

type Measure struct {
	Metric      string `json:"metric,omitempty" jsonschema:"mean (default), rows, sum or rate. Supply no value for rows."`
	Value       string `json:"value,omitempty" jsonschema:"Numeric field. For rates this is the numerator."`
	Denominator string `json:"denominator,omitempty" jsonschema:"For rate only. Use paired nonnegative exposures."`
	Additive    bool   `json:"additive,omitempty" jsonschema:"Required true for sums or rates. Confirm additive units, disjoint rows and no totals mixed with components."`
}

func (m *Measure) fields() ([]string, error) {
	if m.Metric == "" {
		m.Metric = "mean"
	}
	if m.Metric == "rows" && m.Value == "" && m.Denominator == "" && !m.Additive {
		return nil, nil
	}
	if m.Value == "" {
		return nil, invalid("supply a measurement or use metric rows without a measurement")
	}
	switch m.Metric {
	case "mean":
		if m.Denominator == "" && !m.Additive {
			return []string{m.Value}, nil
		}
	case "sum":
		if m.Denominator == "" && m.Additive {
			return []string{m.Value}, nil
		}
	case "rate":
		if m.Denominator != "" && m.Denominator != m.Value && m.Additive {
			return []string{m.Value, m.Denominator}, nil
		}
	}
	return nil, invalid("rows takes no fields, mean takes value, sum and rate require additive=true, rate also needs a distinct denominator")
}

type bucket struct {
	Counts
	total, base sum
}

func (m Measure) observe(s Source, b binding, r []string, g *bucket, nonnegative bool) error {
	if m.Metric == "rows" {
		g.Counts.add(1, valid)
		return nil
	}
	x, kind := s.number(r[b[m.Value]])
	if nonnegative && kind == valid && x < 0 {
		return invalid("row share requires nonnegative inputs")
	}
	if m.Metric == "rate" {
		y, other := s.number(r[b[m.Denominator]])
		if other == valid && y < 0 {
			other = bad
		}
		kind = max(kind, other)
		if kind == valid {
			g.base.add(y)
		}
	}
	g.Counts.add(x, kind)
	if kind == valid {
		g.total.add(x)
	}
	return nil
}
func (g bucket) value(m Measure) *float64 {
	if g.Valid == 0 {
		return nil
	}
	switch m.Metric {
	case "rows":
		return ref(float64(g.Rows))
	case "sum":
		return ref(g.total.value())
	case "rate":
		if g.base.value() == 0 {
			return nil
		}
		return ref(g.total.value() / g.base.value())
	default:
		return ref(g.total.value() / float64(g.Valid))
	}
}

type PivotRequest struct {
	Source
	Measure
	Row      string `json:"row" jsonschema:"Categorical row key."`
	Column   string `json:"column" jsonschema:"Distinct column key. At most 64 values."`
	RowShare bool   `json:"row_share,omitempty" jsonschema:"Percentage of each row total for counts or nonnegative additive sums."`
}
type PivotCell struct {
	Column string `json:"column"`
	Counts
	Value *float64 `json:"value"`
	Share *float64 `json:"row_share_percent"`
}
type PivotRow struct {
	Label string      `json:"label"`
	Cells []PivotCell `json:"cells"`
}
type PivotResult = Result[PivotRequest, PivotRow]

func Pivot(ctx context.Context, root string, q PivotRequest) (PivotResult, error) {
	fields, err := q.fields()
	if err != nil {
		return PivotResult{}, err
	}
	if q.Column == q.Row || q.RowShare && q.Metric != "sum" && q.Metric != "rows" {
		return PivotResult{}, invalid("use distinct keys. Only rows or sum supports row_share")
	}
	cells := map[string]map[string]*bucket{}
	cols := map[string]bool{}
	cellCount := 0
	audit, err := q.scan(ctx, root, append(fields, q.Row, q.Column), func(a *Audit, b binding, r []string) error {
		x, y := r[b[q.Row]], r[b[q.Column]]
		if x == tables.Null || y == tables.Null || strings.TrimSpace(x) == "" || strings.TrimSpace(y) == "" {
			a.MissingKey++
			return nil
		}
		if len(x) > maxLabelBytes || len(y) > maxLabelBytes {
			return budget("key exceeds 256 bytes")
		}
		if !cols[y] {
			if len(cols) >= 64 {
				return budget("more than 64 pivot columns")
			}
			cols[strings.Clone(y)] = true
		}
		row := cells[x]
		if row == nil {
			if len(cells) >= maxKeys {
				return budget("more than 20000 pivot rows")
			}
			row = map[string]*bucket{}
			cells[strings.Clone(x)] = row
		}
		g := row[y]
		if g == nil {
			cellCount++
			if cellCount > 100000 {
				return budget("more than 100000 occupied cells")
			}
			g = &bucket{}
			row[strings.Clone(y)] = g
		}
		a.Selected++
		return q.observe(q.Source, b, r, g, q.RowShare)
	})
	if err != nil {
		return PivotResult{}, err
	}
	labels, columns := sortedKeys(cells), sortedKeys(cols)
	return output(q.Source, "table-pivot-v1", q, audit, len(labels), func(i int) PivotRow {
		row := PivotRow{Label: labels[i]}
		var total sum
		complete := true
		for _, col := range columns {
			cell := PivotCell{Column: col}
			if g := cells[row.Label][col]; g != nil {
				cell.Counts = g.Counts
				cell.Value = g.value(q.Measure)
				if g.Rows != g.Valid {
					complete = false
				}
				if cell.Value != nil {
					total.add(*cell.Value)
				}
			}
			row.Cells = append(row.Cells, cell)
		}
		if q.RowShare && complete && total.value() > 0 {
			for i, cell := range row.Cells {
				if cell.Value != nil {
					row.Cells[i].Share = ref(100 * (*cell.Value) / total.value())
				}
			}
		}
		return row
	}, "Exact label order. Missing combinations remain null. Row shares use observed cells with complete measurements and a positive total. Rates use sums of complete pairs only.", nil)
}

// A comparison may combine two territory filters and two time windows.
// Reject overlaps before scanning, including when a slice would be empty.
type Window struct {
	Start string `json:"start"`
	End   string `json:"end"`
}
type CompareRequest struct {
	Source
	Measure
	GroupBy          []string          `json:"group_by,omitempty" jsonschema:"Exact common keys for each comparison. Up to four fields."`
	Baseline         map[string]string `json:"baseline,omitempty" jsonschema:"Exact field filters defining the baseline cohort."`
	Comparison       map[string]string `json:"comparison,omitempty" jsonschema:"Exact field filters defining the second cohort."`
	Time             string            `json:"time,omitempty" jsonschema:"Timestamp or calendar date column for paired time windows."`
	Timezone         string            `json:"timezone,omitempty" jsonschema:"UTC or Europe/Madrid. Required for timestamps without an offset."`
	BaselineWindow   *Window           `json:"baseline_window,omitempty" jsonschema:"Inclusive start and exclusive end. Use ISO dates or RFC3339 timestamps."`
	ComparisonWindow *Window           `json:"comparison_window,omitempty"`
}
type ComparisonRow struct {
	Group            []string `json:"group"`
	Baseline         *float64 `json:"baseline"`
	Comparison       *float64 `json:"comparison"`
	BaselineCounts   Counts   `json:"baseline_counts"`
	ComparisonCounts Counts   `json:"comparison_counts"`
	Difference       *float64 `json:"difference"`
	PercentChange    *float64 `json:"percent_change"`
}
type ComparisonResult = Result[CompareRequest, ComparisonRow]

type interval struct{ lo, hi time.Time }

func (w interval) contains(start, end time.Time) bool {
	return !start.Before(w.lo) && start.Before(w.hi) && !end.After(w.hi)
}

func Compare(ctx context.Context, root string, q CompareRequest) (ComparisonResult, error) {
	fields, err := q.fields()
	if err != nil {
		return ComparisonResult{}, err
	}
	if err = checkGroups(q.GroupBy); err != nil {
		return ComparisonResult{}, err
	}
	fields = append(fields, q.GroupBy...)
	if len(q.Baseline) > 8 || len(q.Comparison) > 8 {
		return ComparisonResult{}, invalid("at most eight fields per cohort")
	}
	disjoint := false
	for name, v := range q.Baseline {
		if x, ok := q.Comparison[name]; ok && x != v {
			disjoint = true
		}
	}
	fields = append(fields, sortedKeys(q.Baseline)...)
	fields = append(fields, sortedKeys(q.Comparison)...)
	var left, right interval
	clock, err := newClock(q.Timezone)
	if err != nil {
		return ComparisonResult{}, err
	}
	if q.Time != "" || q.BaselineWindow != nil || q.ComparisonWindow != nil || q.Timezone != "" {
		if q.Time == "" || q.BaselineWindow == nil || q.ComparisonWindow == nil {
			return ComparisonResult{}, invalid("supply time and both windows together")
		}
		fields = append(fields, q.Time)
		if left, err = clock.window(*q.BaselineWindow); err != nil {
			return ComparisonResult{}, err
		}
		if right, err = clock.window(*q.ComparisonWindow); err != nil {
			return ComparisonResult{}, err
		}
		disjoint = disjoint || !left.hi.After(right.lo) || !right.hi.After(left.lo)
	}
	if !disjoint {
		return ComparisonResult{}, invalid("cohorts must differ on a common exact field or use non-overlapping windows")
	}
	groups := map[string]*[2]bucket{}
	audit, err := q.scan(ctx, root, fields, func(a *Audit, b binding, r []string) error {
		first, second := b.matches(r, q.Baseline), b.matches(r, q.Comparison)
		if !first && !second {
			a.Outside++
			return nil
		}
		if q.Time != "" {
			stamp, ok := clock.parse(r[b[q.Time]])
			if !ok {
				a.InvalidTime++
				return nil
			}
			first = first && left.contains(stamp.start, stamp.end)
			second = second && right.contains(stamp.start, stamp.end)
			if !first && !second {
				a.Outside++
				return nil
			}
		}
		key, ok, err := keyOf(b, r, q.GroupBy)
		if err != nil {
			return err
		}
		if !ok {
			a.MissingKey++
			return nil
		}
		group := groups[key]
		if group == nil {
			if len(groups) >= maxKeys {
				return budget("more than 20000 groups")
			}
			group = &[2]bucket{}
			groups[strings.Clone(key)] = group
		}
		side := 0
		if second {
			side = 1
		}
		a.Selected++
		return q.observe(q.Source, b, r, &group[side], false)
	})
	if err != nil {
		return ComparisonResult{}, err
	}
	keys := sortedKeys(groups)
	return output(q.Source, "group-comparison-v1", q, audit, len(keys), func(i int) ComparisonRow {
		g := groups[keys[i]]
		r := ComparisonRow{Group: labels(keys[i]), Baseline: g[0].value(q.Measure), Comparison: g[1].value(q.Measure), BaselineCounts: g[0].Counts, ComparisonCounts: g[1].Counts}
		if r.Baseline != nil && r.Comparison != nil {
			r.Difference = ref(*r.Comparison - *r.Baseline)
			if *r.Baseline != 0 {
				r.PercentChange = ref(100 * (*r.Difference) / (*r.Baseline))
			}
		}
		return r
	}, "Difference is comparison minus baseline. Percent change divides by the signed baseline. Missing cohorts and undefined rates stay null. Calendar rows must fit wholly inside a window.", nil)
}
