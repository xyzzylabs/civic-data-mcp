package analytics

import (
	"context"
	"slices"
	"time"
)

type SeriesRequest struct {
	Source
	Measure
	Time     string `json:"time" jsonschema:"ISO date, year, month, RFC3339 or compact YYYYMMDDhhmmss field."`
	Grain    string `json:"grain" jsonschema:"hour, day, month or year. No finer than source precision."`
	Timezone string `json:"timezone,omitempty" jsonschema:"UTC or Europe/Madrid. Required for timestamps without an offset. Defaults to UTC for explicit instants."`
	Season   string `json:"season,omitempty" jsonschema:"Optional hour of day, weekday or month of year seasonal profile."`
	Start    string `json:"start,omitempty" jsonschema:"Optional inclusive aligned boundary. Set with end."`
	End      string `json:"end,omitempty" jsonschema:"Optional exclusive aligned boundary."`
}
type Seasonal struct {
	Label    string   `json:"label"`
	Periods  int      `json:"periods"`
	Observed int      `json:"observed"`
	Mean     *float64 `json:"mean"`
}
type SeriesSummary struct {
	Start      string     `json:"start,omitempty"`
	End        string     `json:"end,omitempty"`
	Observed   int        `json:"observed_periods"`
	Gaps       int        `json:"gap_periods"`
	NoRows     int        `json:"empty_periods"`
	LongestGap int        `json:"longest_gap"`
	Anomalies  int        `json:"anomaly_periods"`
	Low        *float64   `json:"lower_fence"`
	High       *float64   `json:"upper_fence"`
	Slope      *float64   `json:"slope_per_period"`
	Intercept  *float64   `json:"intercept"`
	R2         *float64   `json:"r_squared"`
	Season     []Seasonal `json:"seasonal_profile,omitempty"`
}
type SeriesRow struct {
	Period string `json:"period"`
	Counts
	Value   *float64 `json:"value"`
	Gap     bool     `json:"gap"`
	Anomaly bool     `json:"anomaly"`
}

type SeriesResult = Result[SeriesRequest, SeriesRow]

func seasonalName(t time.Time, season string) string {
	switch season {
	case "hour":
		return t.Format("15")
	case "weekday":
		return t.Weekday().String()
	default:
		return t.Month().String()
	}
}

func Series(ctx context.Context, root string, q SeriesRequest) (SeriesResult, error) {
	fields, err := q.fields()
	if err != nil {
		return SeriesResult{}, err
	}
	if !slices.Contains([]string{"hour", "day", "month", "year"}, q.Grain) {
		return SeriesResult{}, invalid("unsupported grain")
	}
	switch q.Season {
	case "":
	case "hour", "weekday", "month":
		if q.Grain == "year" || q.Grain == "month" && q.Season != "month" || q.Grain == "day" && q.Season == "hour" {
			return SeriesResult{}, invalid("season is finer than the grain")
		}
	default:
		return SeriesResult{}, invalid("unknown season")
	}
	c, err := newClock(q.Timezone)
	if err != nil {
		return SeriesResult{}, err
	}
	var bounds interval
	fixed := q.Start != "" || q.End != ""
	if fixed {
		bounds, err = c.window(Window{q.Start, q.End})
		if err != nil {
			return SeriesResult{}, err
		}
		if !floor(bounds.lo, q.Grain).Equal(bounds.lo) || !floor(bounds.hi, q.Grain).Equal(bounds.hi) {
			return SeriesResult{}, invalid("align both boundaries to the requested grain")
		}
	}
	groups := map[time.Time]*bucket{}
	audit, err := q.scan(ctx, root, append(fields, q.Time), func(a *Audit, b binding, r []string) error {
		stamp, ok := c.parse(r[b[q.Time]])
		if !ok {
			a.InvalidTime++
			return nil
		}
		t := floor(stamp.start, q.Grain)
		end := next(t, q.Grain)
		if stamp.end.After(end) {
			a.InvalidTime++
			return nil
		}
		if fixed && !bounds.contains(t, end) {
			a.Outside++
			return nil
		}
		if !fixed {
			if len(groups) == 0 || t.Before(bounds.lo) {
				bounds.lo = t
			}
			if len(groups) == 0 || end.After(bounds.hi) {
				bounds.hi = end
			}
		}
		g := groups[t]
		if g == nil {
			if len(groups) >= maxPeriods {
				return budget("more than 20000 periods. Narrow the window or use a coarser grain")
			}
			g = &bucket{}
			groups[t] = g
		}
		a.Selected++
		return q.observe(q.Source, b, r, g, false)
	})
	if err != nil {
		return SeriesResult{}, err
	}

	var summary SeriesSummary
	if fixed || len(groups) > 0 {
		summary.Start = period(bounds.lo, q.Grain)
		summary.End = period(bounds.hi, q.Grain)
	}
	var all []SeriesRow
	var values []float64
	var trend pairs
	var run int
	var seasonNames []string
	seasons := map[string]*seasonStats{}
	for t := bounds.lo; t.Before(bounds.hi); t = next(t, q.Grain) {
		if len(all) >= maxPeriods {
			return SeriesResult{}, budget("more than 20000 periods including gaps")
		}
		if err = ctx.Err(); err != nil {
			return SeriesResult{}, err
		}
		r := SeriesRow{Period: period(t, q.Grain)}
		if g := groups[t]; g != nil {
			r.Counts = g.Counts
			r.Value = g.value(q.Measure)
		} else {
			summary.NoRows++
		}
		r.Gap = r.Value == nil
		if r.Gap {
			run++
			summary.Gaps++
			summary.LongestGap = max(summary.LongestGap, run)
		} else {
			run = 0
			summary.Observed++
			values = append(values, *r.Value)
			trend.add(float64(len(all)), *r.Value)
		}
		if q.Season != "" {
			name := seasonalName(t, q.Season)
			if seasons[name] == nil {
				seasons[name] = &seasonStats{}
				seasonNames = append(seasonNames, name)
			}
			s := seasons[name]
			s.periods++
			if !r.Gap {
				s.n++
				s.total.add(*r.Value)
			}
		}
		all = append(all, r)
	}
	for _, name := range seasonNames {
		s := seasons[name]
		season := Seasonal{Label: name, Periods: s.periods, Observed: s.n}
		if s.n > 0 {
			season.Mean = ref(s.total.value() / float64(s.n))
		}
		summary.Season = append(summary.Season, season)
	}
	if trend.n >= 2 && trend.xx > 0 {
		slope := trend.xy / trend.xx
		summary.Slope = ref(slope)
		summary.Intercept = ref(trend.y0 + trend.my - slope*(trend.x0+trend.mx))
		if r := trend.pearson(); r != nil {
			summary.R2 = ref(*r * *r)
		}
	}
	if len(values) >= 8 {
		slices.Sort(values)
		q1, q3 := quantile(values, 25), quantile(values, 75)
		span := 1.5 * (q3 - q1)
		summary.Low = ref(q1 - span)
		summary.High = ref(q3 + span)
		for i, r := range all {
			if !r.Gap && (*r.Value < *summary.Low || *r.Value > *summary.High) {
				all[i].Anomaly = true
				summary.Anomalies++
			}
		}
	}
	return output(q.Source, "table-series-v1", q, audit, len(all), func(i int) SeriesRow { return all[i] }, "OLS uses zero-based bucket ordinals, leaving gaps in place. Season means weight observed buckets equally. Tukey fences use at least eight observed buckets without seasonal adjustment. Flags are descriptive. Invalid or ambiguous timestamps and coarse calendar rows are excluded.", &summary)
}

type seasonStats struct {
	periods, n int
	total      sum
}
