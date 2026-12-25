package analytics

import (
	"context"
	"math"
	"slices"
	"strings"
)

type StatsRequest struct {
	Source
	Value         string    `json:"value" jsonschema:"Visible numeric field."`
	GroupBy       []string  `json:"group_by,omitempty" jsonschema:"Up to four exact key fields."`
	CorrelateWith string    `json:"correlate_with,omitempty" jsonschema:"Second numeric field for Pearson r on complete pairs."`
	Percentiles   []float64 `json:"percentiles,omitempty" jsonschema:"Distinct percentile levels from 0 to 100. Defaults to 5, 25, 75 and 95."`
}

type Quantile struct {
	Percentile float64 `json:"percentile"`
	Value      float64 `json:"value"`
}
type StatsRow struct {
	Group []string `json:"group"`
	Counts
	Min         *float64   `json:"min"`
	Max         *float64   `json:"max"`
	Mean        *float64   `json:"mean"`
	Median      *float64   `json:"median"`
	Stddev      *float64   `json:"stddev" jsonschema:"Sample standard deviation, null below two valid observations."`
	Percentiles []Quantile `json:"percentiles"`
	PairCount   int        `json:"pair_count"`
	Correlation *float64   `json:"correlation" jsonschema:"Pearson r, null without two complete nonconstant pairs."`
}
type StatsResult = Result[StatsRequest, StatsRow]

// Shift the origin to the first pair before online covariance updates.
// The same estimator gives the fitted slope in equally spaced bucket units.
type pairs struct {
	n                          int
	x0, y0, mx, my, xx, yy, xy float64
}

func (p *pairs) add(x, y float64) {
	if p.n == 0 {
		p.x0 = x
		p.y0 = y
	}
	p.n++
	x -= p.x0
	y -= p.y0
	dx, dy := x-p.mx, y-p.my
	p.mx += dx / float64(p.n)
	p.my += dy / float64(p.n)
	p.xx += dx * (x - p.mx)
	p.yy += dy * (y - p.my)
	p.xy += dx * (y - p.my)
}
func (p pairs) pearson() *float64 {
	if p.n < 2 || p.xx <= 0 || p.yy <= 0 {
		return nil
	}
	return ref(max(-1, min(1, p.xy/(math.Sqrt(p.xx)*math.Sqrt(p.yy)))))
}
func quantile(values []float64, percent float64) float64 {
	i := float64(len(values)-1) * (percent / 100)
	k := int(i)
	if k == len(values)-1 {
		return values[k]
	}
	return values[k] + (i-float64(k))*(values[k+1]-values[k])
}

type statistics struct {
	counts Counts
	values []float64
	pair   pairs
}

func (s *statistics) render(key string, ps []float64) StatsRow {
	v := s.values
	row := StatsRow{Group: labels(key), Counts: s.counts, Percentiles: []Quantile{}, PairCount: s.pair.n, Correlation: s.pair.pearson()}
	if len(v) == 0 {
		return row
	}
	slices.Sort(v)
	row.Min, row.Max = ref(v[0]), ref(v[len(v)-1])
	row.Median = ref(quantile(v, 50))
	for _, p := range ps {
		row.Percentiles = append(row.Percentiles, Quantile{p, quantile(v, p)})
	}
	var total sum
	for _, x := range v {
		total.add(x)
	}
	row.Mean = ref(total.value() / float64(len(v)))
	if len(v) > 1 {
		// Use a nearby origin to preserve small differences between large values.
		var deviations, squares sum
		for _, x := range v {
			deviations.add(x - *row.Median)
		}
		offset := deviations.value() / float64(len(v))
		for _, x := range v {
			d := (x - *row.Median) - offset
			squares.add(d * d)
		}
		row.Stddev = ref(math.Sqrt(squares.value() / float64(len(v)-1)))
	}
	return row
}

func Analyze(ctx context.Context, root string, q StatsRequest) (StatsResult, error) {
	if q.Value == "" || q.CorrelateWith == q.Value {
		return StatsResult{}, invalid("use a value and optionally a distinct correlate_with column")
	}
	if err := checkGroups(q.GroupBy); err != nil {
		return StatsResult{}, err
	}
	if len(q.Percentiles) == 0 {
		q.Percentiles = []float64{5, 25, 75, 95}
	}
	if len(q.Percentiles) > 16 {
		return StatsResult{}, invalid("at most 16 percentiles")
	}
	for i, p := range q.Percentiles {
		if math.IsNaN(p) || p < 0 || p > 100 || slices.Contains(q.Percentiles[:i], p) {
			return StatsResult{}, invalid("expected distinct percentiles from 0 to 100")
		}
	}
	fields := append([]string{q.Value}, q.GroupBy...)
	if q.CorrelateWith != "" {
		fields = append(fields, q.CorrelateWith)
	}
	groups := map[string]*statistics{}
	samples := 0
	audit, err := q.scan(ctx, root, fields, func(a *Audit, b binding, r []string) error {
		key, ok, err := keyOf(b, r, q.GroupBy)
		if err != nil {
			return err
		}
		if !ok {
			a.MissingKey++
			return nil
		}
		g := groups[key]
		if g == nil {
			if len(groups) >= maxKeys {
				return budget("more than 20000 groups")
			}
			g = &statistics{}
			groups[strings.Clone(key)] = g
		}
		a.Selected++
		x, kind := q.number(r[b[q.Value]])
		g.counts.add(x, kind)
		if kind != valid {
			return nil
		}
		samples++
		if samples > maxSamples {
			return budget("more than five million numeric samples. Apply a filter")
		}
		g.values = append(g.values, x)
		if q.CorrelateWith != "" {
			if y, state := q.number(r[b[q.CorrelateWith]]); state == valid {
				g.pair.add(x, y)
			}
		}
		return nil
	})
	if err != nil {
		return StatsResult{}, err
	}
	keys := sortedKeys(groups)
	return output(q.Source, "table-statistics-v1", q, audit, len(keys), func(i int) StatsRow {
		return groups[keys[i]].render(keys[i], q.Percentiles)
	}, "Binary64 measurements. Type-7 quantiles and sample standard deviation use valid values. Pearson uses only paired rows and cannot establish causation.", nil)
}
