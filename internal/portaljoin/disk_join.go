package portaljoin

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"strings"
)

// All components except the fixed-width grid suffix are labels or JSON
// scalars, which cannot contain literal NUL. Keep the entire key on disk.
func diskKey(k *keyed, width int) string {
	return strings.Join([]string{k.bucket, k.code[:width], k.extra[0], k.extra[1], k.extra[2], k.extra[3]}, "\x00")
}

// A pair at most radius metres apart cannot differ by more than one
// cell in either coordinate. Use the maximum admitted latitude (43.5)
// for longitude and round outward. The final comparison uses distance.
type diskGrid struct{ dx, dy float64 }

func gridFor(radius float64) diskGrid {
	if radius == 0 {
		return diskGrid{}
	}
	dy := radius * 180 / (6371000 * math.Pi) * 1.000001
	return diskGrid{dy / math.Cos(43.5*math.Pi/180), dy}
}
func (g diskGrid) cell(key string, p Point, i, j int) string {
	if g.dy == 0 {
		return key
	}
	var b [8]byte
	binary.LittleEndian.PutUint32(b[:], uint32(int(p.Lon/g.dx)+i))
	binary.LittleEndian.PutUint32(b[4:], uint32(int(p.Lat/g.dy)+j))
	return key + string(b[:])
}

func diskJoin(ctx context.Context, root string, q Request, w window, emit func(Match) error) (result Result, err error) {
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	dir, err := os.MkdirTemp("", "civic-join-")
	if err != nil {
		return Result{}, diskError()
	}
	stats := &Stats{Strategy: "disk_sorted"}
	d := &diskIndex{stats: stats}
	defer func() {
		closeErr := d.close()
		if cleanErr := os.RemoveAll(dir); cleanErr != nil || closeErr != nil {
			result, err = Result{}, diskError()
		}
	}()
	if err := d.init(dir); err != nil {
		return Result{}, err
	}
	c := collector{emit: emit, out: Result{Execution: stats, Version: bulkVersion, Request: q, Matches: []Match{}, Note: bulkNote,
		Left: Side{Excluded: map[string]int{}}, Right: Side{Excluded: map[string]int{}}}}
	out := &c.out
	left, lwidth, err := selectedStream(ctx, root, q, w, &out.Left)
	if err != nil {
		return Result{}, err
	}
	swapped := q
	swapped.Left, swapped.Right = q.Right, q.Left
	right, rwidth, err := selectedStream(ctx, root, swapped, w, &out.Right)
	if err != nil {
		return Result{}, err
	}
	width := 0
	residual := false
	if q.SameMunicipality {
		width = 5
		if lwidth == 6 && rwidth == 6 {
			width = 6
		} else {
			residual = lwidth != 5 && rwidth != 5
		}
	}
	grid := gridFor(q.PairRadiusM)
	if grid.dy > 0 {
		stats.Strategy = "disk_sorted_grid"
	}
	if err = right(&out.Right, func(k *keyed, row Row) error {
		return d.add(grid.cell(diskKey(k, width), k.point, 0, 0), k, row, q.Right.Columns)
	}); err != nil {
		return Result{}, err
	}
	if err = d.merge(ctx); err != nil {
		return Result{}, err
	}
	if d.indexed != out.Right.EligibleRows {
		return Result{}, diskError()
	}
	// Plain group counts mark the first posting per group. Residual and
	// radius comparisons mark each matched right source offset separately.
	seen := make([]bool, out.Right.Scope.Rows)
	buckets := map[string]bool{}
	points := map[[2]Point]bool{}
	err = left(&out.Left, func(a *keyed, row Row) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		before := out.TotalPairs
		key := diskKey(a, width)
		if grid.dy == 0 && !residual {
			span, err := d.lookup(key)
			if err != nil || span.count == 0 {
				return err
			}
			if !seen[span.start] {
				seen[span.start] = true
				out.Right.MatchedRows += span.count
			}
			if before > math.MaxInt-span.count {
				return fail("budget_exceeded", "pair count exceeds platform integer range")
			}
			start, end := 0, span.count
			if emit == nil {
				start = max(0, q.Offset-before)
				end = min(end, q.Offset-before+q.Limit)
			}
			for n := start; n < end; n++ {
				if n%1024 == 0 && ctx.Err() != nil {
					return ctx.Err()
				}
				p, err := d.posting(span.start + n)
				if err != nil {
					return err
				}
				if err = d.output(&c, row, a, p, 0, before+n); err != nil {
					return err
				}
			}
			out.TotalPairs += span.count
		} else {
			err := d.candidates(ctx, key, a.point, grid, func(p diskPosting) error {
				if residual && len(a.code) == 6 && p[28] != 0 && a.code[5] != p[28] {
					return nil
				}
				var metres float64
				if q.PairRadiusM > 0 {
					b := p.point()
					metres = distance(a.point, b)
					if metres > q.PairRadiusM {
						return nil
					}
					points[[2]Point{a.point, b}] = true
					if len(points) > 1000000 {
						return fail("budget_exceeded", "more than one million distinct coordinate pairs")
					}
				}
				id := p.offset()
				if id < 0 || id >= len(seen) {
					return diskError()
				}
				if !seen[id] {
					seen[id] = true
					out.Right.MatchedRows++
				}
				if err := d.output(&c, row, a, p, metres, out.TotalPairs); err != nil {
					return err
				}
				out.TotalPairs++
				return nil
			})
			if err != nil {
				return err
			}
		}
		if before != out.TotalPairs {
			out.Left.MatchedRows++
			if q.Grain != "" {
				buckets[a.bucket] = true
				if len(buckets) > 1000000 {
					return fail("budget_exceeded", "more than one million distinct matched buckets")
				}
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if q.PairRadiusM > 0 {
		n := len(points)
		out.DistinctPointPairs = &n
	}
	if q.Grain != "" {
		n := len(buckets)
		out.MatchedBuckets = &n
	}
	return finishJoin(out, emit)
}

func (d *diskIndex) output(c *collector, row Row, a *keyed, p diskPosting, metres float64, ordinal int) error {
	q := &c.out.Request
	visible := ordinal >= q.Offset && ordinal-q.Offset < q.Limit
	if !visible && c.emit == nil {
		return nil
	}
	if p.offset() < 0 || p.offset() >= c.out.Right.Scope.Rows {
		return diskError()
	}
	values, err := d.projection(p)
	if err != nil {
		return err
	}
	return c.addProjected(row, a, &keyed{index: p.offset()}, values, metres, visible)
}

// Merge the nine neighboring spans by original source offset. This
// preserves left-major output order without materializing dense cells.
func (d *diskIndex) candidates(ctx context.Context, key string, point Point, grid diskGrid, visit func(diskPosting) error) error {
	type cursor struct {
		span diskSpan
		p    diskPosting
	}
	var cursors [9]cursor
	n, delta := 0, 0
	if grid.dy > 0 {
		delta = 1
	}
	for i := -delta; i <= delta; i++ {
		for j := -delta; j <= delta; j++ {
			span, err := d.lookup(grid.cell(key, point, i, j))
			if err != nil {
				return err
			}
			if span.count == 0 {
				continue
			}
			// Every posting in the selected cells needs a residual test.
			if span.count > 20000000-d.stats.Tested {
				return fail("budget_exceeded", "more than 20 million disk candidate tests. Partition the inputs or select additional keys")
			}
			d.stats.Tested += span.count
			p, err := d.posting(span.start)
			if err != nil {
				return err
			}
			cursors[n] = cursor{span, p}
			n++
		}
	}
	for n > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		best := 0
		for i := 1; i < n; i++ {
			if cursors[i].p.offset() < cursors[best].p.offset() {
				best = i
			}
		}
		c := &cursors[best]
		if err := visit(c.p); err != nil {
			return err
		}
		c.span.count--
		if c.span.count == 0 {
			n--
			*c = cursors[n]
		} else {
			c.span.start++
			p, err := d.posting(c.span.start)
			if err != nil {
				return err
			}
			c.p = p
		}
	}
	return nil
}
