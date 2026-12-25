package portaljoin

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// BatchCapture retains one verified page for an offline catalog sweep.
// A new sweep must call PrepareCapture again to detect changes on disk.
type BatchCapture struct {
	id      string
	table   table
	bytes   int
	sources map[string]bool

	mu    sync.Mutex
	cache map[batchAxes]*batchKeys
}

// Only the choice of axes and calendar scheme affect key construction.
// Distances change the comparison but never the point keys.
type batchAxes struct {
	grain, zone                      string
	municipality, radius, intersects bool
}

type batchKeys struct {
	keys   []keyed
	area   bool
	review error
}

// BatchResult counts eligible rows and their partners across the two
// captured pages only. Counts are meaningful only for measured statuses.
type BatchResult struct {
	Status        string `json:"status"`
	TotalPairs    int    `json:"total_pairs"`
	Partial       bool   `json:"partial"`
	SharedSource  bool   `json:"shared_source"`
	LeftMatched   int    `json:"left_matched"`
	RightMatched  int    `json:"right_matched"`
	LeftEligible  int    `json:"left_eligible"`
	RightEligible int    `json:"right_eligible"`
	Cardinality   string `json:"cardinality,omitempty"`
}

func PrepareCapture(ctx context.Context, root, id string) (*BatchCapture, error) {
	budget := byteLimit
	t, err := loadSide(ctx, root, Input{CaptureIDs: []string{id}}, &budget)
	if err != nil {
		return nil, err
	}
	return newBatchCapture(id, t, byteLimit-budget), nil
}

func newBatchCapture(id string, t table, size int) *BatchCapture {
	return &BatchCapture{id: id, table: t, bytes: size, sources: sourceDigests(t.scope), cache: make(map[batchAxes]*batchKeys)}
}

func (a *BatchCapture) accepts(in Input) bool {
	return a != nil && a.id != "" && len(in.CaptureIDs) == 1 && in.CaptureIDs[0] == a.id &&
		in.TableID == "" && len(in.TableIDs) == 0 && in.SampleID == "" && in.SnapshotID == "" && !in.FullCube &&
		len(in.SpaceFields) == 0 && in.CRS == "" && len(in.TimeFields) == 0 && in.SourceTimezone == "" &&
		len(in.MatchFields) == 0 && in.MunicipalityField == "" && len(in.Columns) == 0
}

func (a *BatchCapture) prepare(ctx context.Context, q Request) (*batchKeys, error) {
	axes := batchAxes{q.Grain, q.Timezone, q.SameMunicipality, q.PairRadiusM != 0, q.SpatialPredicate != ""}
	a.mu.Lock()
	defer a.mu.Unlock()
	if items := a.cache[axes]; items != nil {
		return items, nil
	}
	w, err := q.validate()
	if err != nil {
		return nil, err
	}
	in := Input{CaptureIDs: []string{a.id}}
	side, keys, err := prepare(ctx, a.table, in, q, w)
	if err != nil {
		return nil, err
	}
	items := &batchKeys{keys: keys, area: isArea(side.Space), review: checkReviewedTime(side.Scope, side.Time, in, q)}
	a.cache[axes] = items
	return items, nil
}

func batchError(err error) (BatchResult, error) {
	var e *snapshot.Error
	if errors.As(err, &e) {
		switch e.Code {
		case "unusable_join_key":
			return BatchResult{Status: "needs_review"}, nil
		case "partial_query", "insufficient_precision":
			return BatchResult{Status: e.Code}, nil
		}
	}
	return BatchResult{}, err
}

// Check accepts only catalog suggestions on single pages. No selection,
// window or override may silently reuse keys for a different question.
func (a *BatchCapture) Check(ctx context.Context, b *BatchCapture, q Request) (BatchResult, error) {
	if err := ctx.Err(); err != nil {
		return BatchResult{}, err
	}
	if !a.accepts(q.Left) || !b.accepts(q.Right) || a.id == b.id || q.DiskIndex || q.StreamLeft || q.UniquePairs || q.ExcludeSuspectDates || q.IncludeIntersection ||
		q.Start != "" || q.End != "" || q.TerritoryCode != "" || len(q.TerritoryTableIDs) != 0 || q.Offset != 0 || q.Limit < 0 || q.Limit > 20 ||
		q.SpatialPredicate != "" && q.SpatialPredicate != "intersects" || q.PairRadiusM != 0 && !(q.PairRadiusM >= 1 && q.PairRadiusM <= 10000) {
		return BatchResult{}, invalid("expected a catalog suggestion for the two verified pages")
	}
	if a.bytes+b.bytes > byteLimit {
		return BatchResult{}, fail("budget_exceeded", "captured inputs exceed 64 MiB combined")
	}
	partial := !a.table.scope.Complete || !b.table.scope.Complete
	if q.RequireComplete && partial {
		return BatchResult{Status: "partial_query"}, nil
	}
	left, err := a.prepare(ctx, q)
	if err != nil {
		return batchError(err)
	}
	right, err := b.prepare(ctx, q)
	if err != nil {
		return batchError(err)
	}
	if q.SpatialPredicate != "" && !left.area && !right.area {
		return BatchResult{}, invalid("spatial_predicate requires at least one polygon field")
	}
	if left.review != nil {
		return batchError(left.review)
	}
	if right.review != nil {
		return batchError(right.review)
	}
	out := BatchResult{Partial: partial, LeftEligible: len(left.keys), RightEligible: len(right.keys)}
	for id := range a.sources {
		if b.sources[id] {
			out.SharedSource = true
			break
		}
	}
	// Captures are small, bounded query pages. Comparing the prepared keys
	// directly avoids building a new hash index or R-tree for every partner.
	seen := make([]bool, len(right.keys))
	for i := range left.keys {
		if err := ctx.Err(); err != nil {
			return BatchResult{}, err
		}
		x := &left.keys[i]
		before := out.TotalPairs
		for j := range right.keys {
			y := &right.keys[j]
			if x.bucket != y.bucket || q.SameMunicipality && !sameTown(x.code, y.code) {
				continue
			}
			if q.PairRadiusM > 0 && distance(x.point, y.point) > q.PairRadiusM {
				continue
			}
			if q.SpatialPredicate != "" {
				l, r := x.bounds(0), y.bounds(0)
				if l.MaxX < r.MinX || r.MaxX < l.MinX || l.MaxY < r.MinY || r.MaxY < l.MinY {
					continue
				}
				ok, err := relateAreas(x.area, x.point, y.area, y.point, q.SpatialPredicate)
				if err != nil {
					return BatchResult{}, err
				}
				if !ok {
					continue
				}
			}
			out.TotalPairs++
			if !seen[j] {
				out.RightMatched++
				seen[j] = true
			}
		}
		if out.TotalPairs > before {
			out.LeftMatched++
		}
	}
	out.Status, out.Cardinality = matchSummary(out.TotalPairs, out.LeftEligible, out.RightEligible, out.LeftMatched, out.RightMatched)
	return out, nil
}

// Repeated partners can be detected from row counts alone. A side repeats
// iff the number of matched pairs exceeds its distinct matched row count.
func matchSummary(pairs, leftEligible, rightEligible, leftMatched, rightMatched int) (status, cardinality string) {
	switch {
	case leftEligible == 0 || rightEligible == 0:
		return "no_eligible_rows", ""
	case pairs == 0:
		return "no_overlap", ""
	case pairs == leftMatched && pairs == rightMatched:
		return "matched", "one_to_one"
	case pairs == leftMatched:
		return "matched", "many_to_one"
	case pairs == rightMatched:
		return "matched", "one_to_many"
	default:
		return "matched", "many_to_many"
	}
}

// Matches checks the row count and catalog identity. The inventory accepts
// either the response dataset ID or its request key. Idescat keys omit the
// optional fourth component identifying the territorial breakdown.
func (a *BatchCapture) Matches(portal, dataset string, rows int) bool {
	if a == nil || a.id == "" || portal == "" || dataset == "" || a.table.scope.Portal != portal || len(a.table.rows) != rows {
		return false
	}
	if a.table.scope.DatasetID == dataset {
		return true
	}
	req := a.table.scope.Query
	id := req.DatasetID
	if req.Portal == "idescat" && strings.Count(id, "/") == 3 {
		id = id[:strings.LastIndexByte(id, '/')]
	}
	return req.Portal == portal && id == dataset
}
