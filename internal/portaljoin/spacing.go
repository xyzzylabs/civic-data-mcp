package portaljoin

import (
	"fmt"
	"slices"
	"time"
)

// Spacing describes gaps in the union of timestamps on this slice. Repeated
// timestamps can belong to different stations, territories or cube dimensions.
type Spacing struct {
	Basis    string `json:"basis"`
	Distinct int    `json:"distinct_periods"`
	Repeated int    `json:"repeated_period_rows"`
	Min      string `json:"minimum_gap,omitempty"`
	Max      string `json:"maximum_gap,omitempty"`
	Status   string `json:"status"`
}

// ObservedSpacing retains sub-hour instants before any join bucketing. A
// timezone-free date is a calendar label. A floating clock is not an instant.
func ObservedSpacing(portal string, rows []Row, axis Axis) *Spacing {
	c := axis.Selected
	if axis.Status != "automatic" || c == nil || c.ExplicitOnly || len(c.Fields) == 0 || len(rows) == 0 || c.Valid != len(rows) {
		return nil
	}
	times := make([]time.Time, 0, len(rows))
	for _, row := range rows {
		if c.Kind == "hour" {
			v, why := timeRow(row, c.Fields)
			if why != "" || !v.offset || v.grain != "hour" {
				return nil
			}
			times = append(times, v.t.UTC())
		} else {
			s, why := (Scope{Portal: portal}).stamp(row, *c, time.UTC)
			if why != "" || s.Grain != c.Kind {
				return nil
			}
			times = append(times, s.At)
		}
	}
	slices.SortFunc(times, time.Time.Compare)
	times = slices.Compact(times)
	out := Spacing{Distinct: len(times), Repeated: len(rows) - len(times), Status: "insufficient_periods"}
	switch c.Kind {
	case "hour":
		out.Basis = "elapsed_utc"
	case "day":
		out.Basis = "calendar_days"
	case "year", "quarter", "semester", "month":
		out.Basis = "calendar_months"
	default:
		return nil
	}
	if len(times) < 2 {
		return &out
	}
	var low, high int64
	for i, t := range times[1:] {
		prev := times[i]
		var gap int64
		switch out.Basis {
		case "elapsed_utc":
			delta := t.Sub(prev)
			if !prev.Add(delta).Equal(t) {
				return nil
			}
			gap = int64(delta)
		case "calendar_days":
			gap = (t.Unix() - prev.Unix()) / 86400
		case "calendar_months":
			gap = int64((t.Year()-prev.Year())*12 + int(t.Month()-prev.Month()))
		}
		if gap <= 0 {
			return nil
		}
		if i == 0 || gap < low {
			low = gap
		}
		high = max(gap, high)
	}
	format := func(v int64) string {
		switch out.Basis {
		case "elapsed_utc":
			return time.Duration(v).String()
		case "calendar_days":
			return fmt.Sprintf("P%dD", v)
		default:
			return fmt.Sprintf("P%dM", v)
		}
	}
	out.Min, out.Max = format(low), format(high)
	if len(times) >= 3 {
		out.Status = "equal_observed_gaps"
		if low != high {
			out.Status = "unequal_observed_gaps"
		}
	}
	return &out
}
