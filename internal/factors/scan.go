package factors

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/analytics"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

type point struct {
	value float64
	ok    bool
}
type series struct {
	name    string
	values  []point
	changes []point
}
type source struct {
	audit  Audit
	fields []series
}

type accumulator struct {
	n                     int
	sum, correction, base float64
	incomplete            bool
}

func (a *accumulator) add(x float64) {
	adjusted := x - a.correction
	total := a.sum + adjusted
	a.correction = (total - a.sum) - adjusted
	a.sum = total
	a.n++
}

type column struct {
	summary Series
	index   int
	bins    []accumulator
}

type scanState struct {
	grid *analytics.PeriodGrid
	seen map[string]bool
	rows int
}

func sameHost(t, c tables.TablePin) bool {
	a, e := url.Parse(t.URL)
	b, f := url.Parse(c.URL)
	return e == nil && f == nil && a.Hostname() != "" && strings.EqualFold(a.Hostname(), b.Hostname())
}

func shared(t, c tables.TablePin) string {
	switch {
	case t.SHA256 == c.SHA256:
		return "same_bytes"
	case t.DatasetID == c.DatasetID:
		return "same_dataset"
	case t.URL == c.URL:
		return "same_url"
	}
	return ""
}

// Detect likely identifiers, codes and calendar attributes conservatively.
// A caller can explicitly select a real measurement excluded by this rule.
func metadata(name string) bool {
	var split strings.Builder
	var prev rune
	for _, r := range name {
		if unicode.IsUpper(r) && unicode.IsLower(prev) {
			split.WriteByte(' ')
		}
		split.WriteRune(unicode.ToLower(r))
		prev = r
	}
	words := strings.FieldsFunc(split.String(), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		switch w {
		case "id", "code", "codi", "codigo", "código", "key", "status", "state", "estat", "estado", "date", "day", "hour", "time", "timestamp", "year", "month", "fecha", "data", "any", "mes", "hora", "lat", "lon", "lng", "latitude", "longitude", "postal", "zip", "index", "uuid", "ref":
			return true
		}
	}
	return false
}

func (s *scanState) scan(ctx context.Context, root string, in Input) (source, error) {
	a := Audit{Series: []Series{}}
	auto := in.Metric == "mean" && in.Value == ""
	var fields []column
	var positions map[string]int
	var timeIndex int
	decimals := analytics.Source{MissingValues: in.MissingValues}
	// Transport feeds often repeat a small set of timestamps for every site.
	// Bound the cache and copy only short keys from the borrowed input.
	cache := map[string]int{}
	scope, err := tables.Scan(ctx, root, in.TableID, nil, func(names, row []string) error {
		s.rows++
		if s.rows > maxRows {
			return budget("more than ten million input rows across all series")
		}
		if positions == nil {
			timeIndex = slices.Index(names, in.Time)
			if timeIndex < 0 {
				return invalid("expected a visible time field")
			}
			positions = map[string]int{}
			for k := range in.Filters {
				j := slices.Index(names, k)
				if j < 0 {
					return invalid("expected visible filter fields")
				}
				positions[k] = j
			}
			if !auto {
				j := slices.Index(names, in.Value)
				if j < 0 && in.Metric != "rows" {
					return invalid("expected a visible value field")
				}
				fields = append(fields, column{summary: Series{Field: in.Value}, index: j})
			} else {
				if len(names) > 64 {
					return budget("automatic detection requires a projection of up to 64 fields")
				}
				for j, k := range names {
					if len(k) > 256 {
						return budget("project shorter column names for detection")
					}
					_, fixed := in.Filters[k]
					if j == timeIndex || fixed {
						continue
					}
					if metadata(k) {
						a.Excluded = append(a.Excluded, Exclusion{k, "possible_identifier_code_or_metadata"})
						continue
					}
					if len(fields) >= maxFields {
						return budget("more than 16 possible measures. Narrow the projection or supply value")
					}
					fields = append(fields, column{summary: Series{Field: k}, index: j})
				}
			}
			for i := range fields {
				fields[i].bins = make([]accumulator, s.grid.Len())
			}
		}
		for k, j := range positions {
			if row[j] == tables.Null || row[j] != in.Filters[k] {
				a.Filtered++
				return nil
			}
		}
		stamp := row[timeIndex]
		index, found := cache[stamp]
		if !found {
			var ok bool
			index, ok = s.grid.Index(stamp)
			if !ok {
				a.InvalidTime++
				return nil
			}
			if len(cache) < 20000 && len(stamp) <= 35 {
				cache[strings.Clone(stamp)] = index
			}
		}
		if index < 0 {
			a.Outside++
			return nil
		}
		a.Selected++
		for j := range fields {
			f := &fields[j]
			x := 1.0
			if in.Metric != "rows" {
				var ok, missing bool
				x, ok, missing = decimals.Decimal(row[f.index])
				if missing {
					f.summary.Missing++
					f.bins[index].incomplete = true
					continue
				}
				if !ok {
					f.summary.Invalid++
					f.bins[index].incomplete = true
					continue
				}
			}
			f.summary.Valid++
			if x == 0 {
				f.summary.Zeros++
			}
			b := &f.bins[index]
			// Center means at the first valid measurement so a constant
			// decimal stays constant across groups with different counts.
			if in.Metric == "mean" {
				if b.n == 0 {
					b.base = x
				}
				x -= b.base
			}
			b.add(x)
		}
		return nil
	})
	if err != nil {
		return source{}, err
	}
	if positions == nil {
		return source{}, invalid("no input records to bind")
	}
	a.Table = *scope.Table
	result := source{}
	for _, f := range fields {
		summary := f.summary
		if auto && (summary.Valid == 0 || summary.Invalid > 0) {
			reason := "nonnumeric_cells"
			if summary.Invalid == 0 {
				reason = "no_observed_values"
			}
			a.Excluded = append(a.Excluded, Exclusion{summary.Field, reason})
			continue
		}
		// Detect repeated series even when automatic discovery and an explicit
		// request select the same column, or identical bytes have alternate pins.
		key, _ := json.Marshal([]any{a.Table.Pin.SHA256, in.Time, in.Metric, summary.Field, in.Filters})
		if s.seen[string(key)] {
			return source{}, invalid("duplicate series, including the target")
		}
		s.seen[string(key)] = true
		if len(s.seen) > 1+maxFields {
			return source{}, budget("more than 16 candidate fields")
		}
		seq := series{name: summary.Field, values: make([]point, len(f.bins)), changes: make([]point, len(f.bins))}
		for i, b := range f.bins {
			if b.n == 0 || in.Metric == "sum" && b.incomplete {
				summary.Gaps++
				continue
			}
			summary.Observed++
			x := b.sum
			if in.Metric == "mean" {
				x = b.base + x/float64(b.n)
			}
			seq.values[i] = point{x, true}
			if i > 0 && seq.values[i-1].ok {
				summary.Changes++
				seq.changes[i] = point{x - seq.values[i-1].value, true}
			}
		}
		result.fields = append(result.fields, seq)
		a.Series = append(a.Series, summary)
	}
	result.audit = a
	return result, nil
}
