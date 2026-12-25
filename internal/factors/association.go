package factors

import (
	"cmp"
	"math"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/analytics"
)

// Shift by the first pair before updating the centered moments. Correlation
// is undefined for constant series even if all their periods are observed.
type pairs struct {
	n                          int
	x0, y0, mx, my, xx, yy, xy float64
}

func (p *pairs) add(x, y float64) {
	if p.n == 0 {
		p.x0, p.y0 = x, y
	}
	x -= p.x0
	y -= p.y0
	p.n++
	dx := x - p.mx
	p.mx += dx / float64(p.n)
	dy := y - p.my
	p.my += dy / float64(p.n)
	p.xx += dx * (x - p.mx)
	p.yy += dy * (y - p.my)
	p.xy += dx * (y - p.my)
}

func associate(grid *analytics.PeriodGrid, target, candidate series, lag int, basis string, minPairs int, shared bool) Row {
	out := Row{Lag: lag}
	factor, first := candidate.changes, 1
	if basis == "levels" {
		factor, first = candidate.values, 0
	}
	var p pairs
	for i := 1; i < grid.Len(); i++ {
		j := i - lag
		if j < first || j >= grid.Len() {
			continue
		}
		out.Possible++
		x, y := target.changes[i], factor[j]
		if !x.ok || !y.ok {
			continue
		}
		if p.n == 0 {
			out.First = grid.Label(i)
		}
		out.Last = grid.Label(i)
		p.add(x.value, y.value)
	}
	out.Pairs = p.n
	switch {
	case p.n < minPairs:
		out.Status = "insufficient_pairs"
	case p.xx <= 0:
		out.Status = "constant_target"
	case p.yy <= 0:
		out.Status = "constant_candidate"
	default:
		r := max(-1.0, min(1.0, p.xy/(math.Sqrt(p.xx)*math.Sqrt(p.yy))))
		out.Correlation = &r
		switch {
		case shared:
			out.Status = "shared_input"
		case lag < 0:
			out.Status = "negative_lag_control"
		default:
			out.Status = "ranked"
		}
	}
	return out
}

func rank(rows []Row) {
	// Preserve input, field and lag order for ties and unranked diagnostics.
	slices.SortStableFunc(rows, func(a, b Row) int {
		if a.Status == "ranked" && b.Status == "ranked" {
			if c := cmp.Compare(math.Abs(*b.Correlation), math.Abs(*a.Correlation)); c != 0 {
				return c
			}
			return cmp.Compare(b.Pairs, a.Pairs)
		}
		if a.Status == "ranked" {
			return -1
		}
		if b.Status == "ranked" {
			return 1
		}
		return 0
	})
	for i := range rows {
		if rows[i].Status != "ranked" {
			break
		}
		n := i + 1
		rows[i].Rank = &n
	}
}
