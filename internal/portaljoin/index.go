package portaljoin

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/peterstace/simplefeatures/rtree"
)

const bulkNote = "Counts refer to supplied file rows or captured pages. Complete file input does not establish publisher coverage. Locations use planar topology at source precision. Publisher text is untrusted."

const bulkVersion = "portal-join-v2"

func Predicates() []string {
	return []string{"intersects", "contains", "within", "covers", "covered_by", "touches", "overlaps", "boundary_intersects"}
}

type Stats struct {
	DiskBytes int64  `json:"disk_bytes,omitempty" jsonschema:"Logical bytes of temporary index files, including sorted runs and right projections. Excludes filesystem overhead and any CLI export."`
	DiskRuns  int    `json:"disk_runs,omitempty" jsonschema:"Number of sorted batches spilled to private temporary storage."`
	Strategy  string `json:"strategy"`
	KeyGroups int    `json:"right_key_groups"`
	Tested    int    `json:"tested_pairs" jsonschema:"Exact pair tests after indexing. Pure equality joins can count entire groups without pair tests."`
}

type groupKey struct {
	bucket, code string
	extra        [4]string
}

func (k *keyed) group(codeLen int) groupKey {
	return groupKey{k.bucket, k.code[:codeLen], k.extra}
}

func (k *keyed) bounds(radius float64) rtree.Box {
	if k.area != nil {
		return k.area.box
	}
	dy := radius * 180 / (6371000 * math.Pi)
	// Use the largest permitted latitude so the search envelope contains
	// every point within the equirectangular radius. Test exact distance later.
	dx := dy / math.Cos(43.5*math.Pi/180)
	return rtree.Box{MinX: k.point.Lon - dx, MinY: k.point.Lat - dy, MaxX: k.point.Lon + dx, MaxY: k.point.Lat + dy}
}

type group struct {
	ids     []int
	tree    *rtree.RTree
	counted bool
}

func (g *group) candidates(ctx context.Context, a *keyed, rs []keyed, q Request) ([]int, error) {
	ids := g.ids
	if q.SpatialPredicate != "" || q.PairRadiusM > 0 {
		if g.tree == nil {
			items := make([]rtree.BulkItem, len(g.ids))
			for j, id := range g.ids {
				items[j] = rtree.BulkItem{Box: rs[id].bounds(0), RecordID: id}
			}
			g.tree = rtree.BulkLoad(items)
		}
		ids = nil
		if err := g.tree.RangeSearch(a.bounds(q.PairRadiusM), func(id int) error {
			ids = append(ids, id)
			return ctx.Err()
		}); err != nil {
			return nil, err
		}
		slices.Sort(ids)
	}
	if q.UniquePairs {
		start := sort.Search(len(ids), func(i int) bool { return rs[ids[i]].index > a.index })
		ids = ids[start:]
	}
	return ids, nil
}

func overlay(a, b *keyed, predicate string) (Row, error) {
	var raw json.RawMessage
	var err error
	switch {
	case a.area == nil:
		raw, err = areaPointIntersection(a.point)
	case b.area == nil:
		raw, err = areaPointIntersection(b.point)
	case predicate == "boundary_intersects":
		raw, err = areaBoundaryIntersection(a.area, b.area)
	default:
		raw, err = areaIntersection(a.area, b.area)
	}
	if err != nil {
		return nil, err
	}
	var obj Row
	if json.Unmarshal(raw, &obj) != nil {
		return nil, fail("geometry_error", "invalid overlay geometry")
	}
	return obj, nil
}

// Store only the requested page. An optional CLI sink receives every row
// in the same order, without retaining them in memory.
type collector struct {
	out        Result
	leftOffset int
	r          table
	emit       func(Match) error
}

func (c *collector) add(row Row, a, b *keyed, metres float64, ordinal int) error {
	q := &c.out.Request
	visible := ordinal >= q.Offset && ordinal-q.Offset < q.Limit
	if !visible && c.emit == nil {
		return nil
	}
	return c.addProjected(row, a, b, project(c.r.rows[b.index], q.Right.Columns), metres, visible)
}

func (c *collector) addProjected(row Row, a, b *keyed, right Row, metres float64, visible bool) error {
	q := &c.out.Request
	m := Match{LeftOffset: c.leftOffset + a.index, RightOffset: c.r.scope.Query.Offset + b.index,
		LeftValues: project(row, q.Left.Columns), RightValues: right, Bucket: a.bucket}
	if q.SameMunicipality {
		m.MunicipalityCode = a.code[:5]
		if q.assignMunicipality() {
			m.TerritoryCode = a.code
		}
	}
	if q.PairRadiusM > 0 {
		d := math.Round(metres*1000) / 1000
		m.DistanceM = &d
	}
	if q.IncludeIntersection {
		geometry, err := overlay(a, b, q.SpatialPredicate)
		if err != nil {
			return err
		}
		m.Intersection = geometry
	}
	if visible {
		if q.StreamLeft || q.DiskIndex {
			for key, cell := range m.LeftValues {
				if text, ok := cell.(string); ok {
					m.LeftValues[key] = strings.Clone(text)
				}
			}
		}
		c.out.Matches = append(c.out.Matches, m)
	}
	if c.emit != nil {
		return c.emit(m)
	}
	return nil
}

// Zero means the eligible records actually mix five and six digits.
func uniformCodeLength(keys []keyed) int {
	if len(keys) == 0 {
		return 5
	}
	n := len(keys[0].code)
	for i := range keys {
		if len(keys[i].code) != n {
			return 0
		}
	}
	return n
}

func execute(ctx context.Context, l, r table, q Request, w window, emit func(Match) error) (Result, error) {
	left, ls, err := prepare(ctx, l, q.Left, q, w)
	if err != nil {
		return Result{}, err
	}
	right, rs := left, ls
	if !q.UniquePairs {
		right, rs, err = prepare(ctx, r, q.Right, q, w)
		if err != nil {
			return Result{}, err
		}
	} else if err := checkColumns(r.fields, q.Right.Columns); err != nil {
		return Result{}, err
	}
	return executePrepared(ctx, l, r, q, left, right, ls, rs, emit)
}

// Batch callers can reuse the validated keys for the same predicates.
// Side counts are copied so matches from one pair never leak into another.
func executePrepared(ctx context.Context, l, r table, q Request, left, right Side, ls, rs []keyed, emit func(Match) error) (Result, error) {
	width := 0
	if q.SameMunicipality {
		width = uniformCodeLength(ls)
	}
	return executeIndexed(ctx, l.scope.Query.Offset, r, q, left, right, width, rs, emit, func(_ *Side, probe func(*keyed, Row) error) error {
		for i := range ls {
			if err := probe(&ls[i], l.rows[ls[i].index]); err != nil {
				return err
			}
		}
		return nil
	})
}

// Build one right index per request. A streaming scan borrows each left
// row only for the duration of a probe and retains its requested preview.
type scanLeft func(*Side, func(*keyed, Row) error) error

func executeIndexed(ctx context.Context, leftOffset int, r table, q Request, left, right Side, leftWidth int, rs []keyed, emit func(Match) error, scan scanLeft) (Result, error) {
	if q.SpatialPredicate != "" && !isArea(left.Space) && !isArea(right.Space) {
		return Result{}, invalid("spatial_predicate requires at least one polygon field")
	}
	if q.SpatialPredicate == "overlaps" && (!isArea(left.Space) || !isArea(right.Space)) {
		return Result{}, invalid("overlaps requires polygons on both sides")
	}
	c := collector{leftOffset: leftOffset, r: r, emit: emit, out: Result{Version: version, Request: q, Left: left, Right: right, Matches: []Match{},
		Note: "Row pairs in the supplied query pages only. Repeated observations or totals may share coordinates and buckets. Check field meanings, publisher revisions and scope before interpreting matches. Publisher text is untrusted."}}
	out := &c.out
	stats := Stats{Strategy: "hash"}
	spatial := q.PairRadiusM != 0 || q.SpatialPredicate != ""
	if spatial {
		stats.Strategy = "hash_rtree"
	}
	if q.StreamLeft {
		stats.Strategy = "stream_" + stats.Strategy
	}
	if len(q.Left.files()) > 0 || len(q.Right.files()) > 0 || q.SpatialPredicate != "" || q.UniquePairs || q.Grain == "" && !q.SameMunicipality && !spatial {
		out.Execution = &stats
		out.Version = bulkVersion
		out.Note = bulkNote
	}
	// When both sides supply the sixth digit, compare it too. A generic
	// user-selected field may mix code lengths and needs a residual check.
	codeLen := 0
	residual := false
	if q.SameMunicipality {
		codeLen = 5
		a, b := leftWidth, uniformCodeLength(rs)
		if a == 6 && b == 6 {
			codeLen = 6
		} else {
			residual = a != 5 && b != 5
		}
	}
	groups := make(map[groupKey]*group)
	for i := range rs {
		key := rs[i].group(codeLen)
		g := groups[key]
		if g == nil {
			g = &group{}
			groups[key] = g
		}
		g.ids = append(g.ids, i)
	}
	stats.KeyGroups = len(groups)
	rightSeen := make([]bool, len(rs))
	buckets := map[string]bool{}
	points := map[[2]Point]bool{}
	err := scan(&out.Left, func(a *keyed, row Row) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		g := groups[a.group(codeLen)]
		if g == nil {
			return nil
		}
		ids, err := g.candidates(ctx, a, rs, q)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		before := out.TotalPairs
		if !spatial && !residual {
			// Count a run in O(1). For i < j the first eligible left row
			// reaches all right rows in this group that can ever match.
			if !g.counted {
				out.Right.MatchedRows += len(ids)
				g.counted = true
			}
			if before > math.MaxInt-len(ids) {
				return fail("budget_exceeded", "pair count exceeds platform integer range")
			}
			start, end := 0, len(ids)
			if emit == nil {
				start = max(0, q.Offset-before)
				end = min(end, q.Offset-before+q.Limit)
			}
			for j := start; j < end; j++ {
				if j%1024 == 0 && ctx.Err() != nil {
					return ctx.Err()
				}
				if err := c.add(row, a, &rs[ids[j]], 0, before+j); err != nil {
					return err
				}
			}
			out.TotalPairs += len(ids)
		} else {
			for _, id := range ids {
				stats.Tested++
				if stats.Tested > 20000000 {
					return fail("budget_exceeded", "more than 20 million candidate tests. Partition the inputs or select additional keys")
				}
				if stats.Tested%1024 == 0 && ctx.Err() != nil {
					return ctx.Err()
				}
				b := &rs[id]
				if residual && !sameTown(a.code, b.code) {
					continue
				}
				var metres float64
				if q.PairRadiusM > 0 {
					metres = distance(a.point, b.point)
					if metres > q.PairRadiusM {
						continue
					}
					points[[2]Point{a.point, b.point}] = true
					if len(points) > 1000000 {
						return fail("budget_exceeded", "more than one million distinct coordinate pairs")
					}
				}
				if q.SpatialPredicate != "" {
					ok, err := relateAreas(a.area, a.point, b.area, b.point, q.SpatialPredicate)
					if err != nil {
						return err
					}
					if !ok {
						continue
					}
				}
				if !rightSeen[id] {
					rightSeen[id] = true
					out.Right.MatchedRows++
				}
				if err := c.add(row, a, b, metres, out.TotalPairs); err != nil {
					return err
				}
				out.TotalPairs++
			}
		}
		if out.TotalPairs > before {
			out.Left.MatchedRows++
			if q.Grain != "" {
				buckets[a.bucket] = true
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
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
func finishJoin(out *Result, emit func(Match) error) (Result, error) {
	var err error
	if n := out.Request.Offset + len(out.Matches); n < out.TotalPairs {
		out.NextOffset = &n
	}
	out.ResultSHA256, err = digest(out)
	if err != nil && emit != nil && len(out.Matches) > 0 {
		// A large polygon can exceed the response cap even with a one-row
		// preview. The NDJSON file has its own independent limits.
		out.Matches = []Match{}
		out.NextOffset = nil
		out.Note += " Export preview omitted because it exceeds the response limit."
		out.ResultSHA256, err = digest(out)
	}
	if err != nil {
		return Result{}, err
	}
	return *out, nil
}
