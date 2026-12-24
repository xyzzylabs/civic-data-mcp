package portaljoin

import (
	"context"
	"slices"
	"sort"
	"time"
)

type PlanRequest struct {
	LeftSampleID      string   `json:"left_sample_id" jsonschema:"Local expanded sample or history ID. Omit the right side for coverage alone."`
	RightSampleID     string   `json:"right_sample_id,omitempty" jsonschema:"Distinct expanded sample or history ID for an executable join suggestion."`
	TerritoryTableIDs []string `json:"territory_table_ids" jsonschema:"Verified municipal polygon table IDs in import order."`
	Timezone          string   `json:"timezone,omitempty"`
	PairRadiusM       float64  `json:"pair_radius_m,omitempty" jsonschema:"Point distance in metres. Defaults to 1000. Omit for polygon intersection."`
	Grain             string   `json:"grain,omitempty" jsonschema:"Default to the finest shared precision. A coarser scale must be intentional."`
}
type PlanResult struct {
	Version      string      `json:"version"`
	Request      PlanRequest `json:"request"`
	Left         Coverage    `json:"left"`
	Right        *Coverage   `json:"right,omitempty"`
	Plan         *PairPlan   `json:"plan,omitempty"`
	Note         string      `json:"note"`
	ResultSHA256 string      `json:"result_sha256,omitempty"`
}

type PairPlan struct {
	LeftSampleID      string      `json:"left_sample_id"`
	RightSampleID     string      `json:"right_sample_id"`
	Status            string      `json:"status"`
	Grain             string      `json:"grain,omitempty"`
	CommonBuckets     int         `json:"common_buckets"`
	CommonTerritories int         `json:"common_territories"`
	CommonCells       int         `json:"common_cells"`
	Options           int         `json:"options"`
	Best              *Suggestion `json:"best,omitempty"`
	Verified          bool        `json:"verified,omitempty"`
}

type Suggestion struct {
	TerritoryCode  string  `json:"territory_code"`
	TerritoryName  string  `json:"territory_name"`
	Start          string  `json:"start"`
	End            string  `json:"end"`
	MatchedBuckets int     `json:"matched_buckets"`
	TotalPairs     int     `json:"total_pairs"`
	Join           Request `json:"join"`
}

type cell struct {
	code string
	at   time.Time
}
type groupsByCell struct {
	rows  map[cell][]*keyed
	dates map[time.Time]bool
	towns map[string]bool
}

func (p *PreparedCoverage) groups(grain string) groupsByCell {
	g := groupsByCell{map[cell][]*keyed{}, map[time.Time]bool{}, map[string]bool{}}
	for i := range p.locations {
		v := &p.locations[i]
		at := v.at
		y, m, d := at.Date()
		switch grain {
		case "year":
			at = time.Date(y, 1, 1, 0, 0, 0, 0, p.loc)
		case "quarter", "semester":
			width := time.Month(intervals[grain].months)
			at = time.Date(y, m-(m-1)%width, 1, 0, 0, 0, 0, p.loc)
		case "month":
			at = time.Date(y, m, 1, 0, 0, 0, 0, p.loc)
		case "day":
			at = time.Date(y, m, d, 0, 0, 0, 0, p.loc)
		}
		k := cell{v.code, at.UTC()}
		g.rows[k] = append(g.rows[k], &v.key)
		g.dates[k.at] = true
		g.towns[k.code] = true
	}
	return g
}

// Inputs are bounded at capture and replay. The planner tests
// predicates directly. Verification uses the indexed production join.
func countPairs(ctx context.Context, l, r []*keyed, radius float64) (int, error) {
	n := 0
	for _, a := range l {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		for _, b := range r {
			if a.area == nil && b.area == nil {
				if distance(a.point, b.point) <= radius {
					n++
				}
				continue
			}
			ok, err := relateAreas(a.area, a.point, b.area, b.point, "intersects")
			if err != nil {
				return 0, err
			}
			if ok {
				n++
			}
		}
	}
	return n, nil
}

type runOption struct {
	code           string
	start, end     time.Time
	buckets, pairs int
}

func (v runOption) better(b runOption) bool {
	if v.buckets != b.buckets {
		return v.buckets > b.buckets
	}
	if v.pairs != b.pairs {
		return v.pairs > b.pairs
	}
	if !v.start.Equal(b.start) {
		return v.start.After(b.start)
	}
	return v.code < b.code
}

// Only adjacent nonempty periods in one municipality may form a run.
func bestRun(matches map[cell]int, loc *time.Location, grain string) (runOption, int) {
	keys := make([]cell, 0, len(matches))
	for k, n := range matches {
		if n > 0 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.code != b.code {
			return a.code < b.code
		}
		return a.at.Before(b.at)
	})
	var current, best runOption
	options := 0
	for _, k := range keys {
		at := k.at.In(loc)
		if k.code != current.code || !at.Equal(current.end) {
			options++
			current = runOption{code: k.code, start: at}
		}
		current.end = nextPeriod(at, grain)
		current.buckets++
		current.pairs += matches[k]
		if current.better(best) {
			best = current
		}
	}
	return best, options
}

func Recommend(ctx context.Context, l, r *PreparedCoverage, radius float64, grain string, verify bool) (PairPlan, error) {
	if err := ctx.Err(); err != nil {
		return PairPlan{}, err
	}
	if l == nil || r == nil || l.boundaries == nil || l.boundaries != r.boundaries || l.loc.String() != r.loc.String() || l.input.SampleID == r.input.SampleID || overlappingHistory(l.Coverage.Scope, r.Coverage.Scope) {
		return PairPlan{}, invalid("use distinct samples with the same boundary index and timezone")
	}
	if !(radius >= 1 && radius <= 10000) || grain != "" && !slices.Contains(grains, grain) {
		return PairPlan{}, invalid("invalid radius or grain")
	}
	p := PairPlan{LeftSampleID: l.input.SampleID, RightSampleID: r.input.SampleID}
	if l.Coverage.Status == "needs_review" || r.Coverage.Status == "needs_review" {
		p.Status = "needs_review"
		return p, nil
	}
	if len(l.locations) == 0 || len(r.locations) == 0 {
		p.Status = "no_eligible_rows"
		return p, nil
	}
	precision := min(slices.Index(grains, l.Coverage.Grain), slices.Index(grains, r.Coverage.Grain))
	if grain == "" {
		grain = grains[precision]
	}
	p.Grain = grain
	if slices.Index(grains, grain) > precision {
		p.Status = "insufficient_precision"
		return p, nil
	}
	left, right := l.groups(grain), r.groups(grain)
	for at := range left.dates {
		if right.dates[at] {
			p.CommonBuckets++
		}
	}
	for code := range left.towns {
		if right.towns[code] {
			p.CommonTerritories++
		}
	}
	matches := map[cell]int{}
	for k, a := range left.rows {
		b := right.rows[k]
		if len(b) == 0 {
			continue
		}
		p.CommonCells++
		n, err := countPairs(ctx, a, b, radius)
		if err != nil {
			return PairPlan{}, err
		}
		if n > 0 {
			matches[k] = n
		}
	}
	if len(matches) == 0 {
		switch {
		case p.CommonBuckets == 0 && p.CommonTerritories == 0:
			p.Status = "no_common_time_or_territory"
		case p.CommonBuckets == 0:
			p.Status = "no_common_time"
		case p.CommonTerritories == 0:
			p.Status = "no_common_territory"
		case p.CommonCells == 0:
			p.Status = "no_joint_support"
		default:
			p.Status = "no_spatial_match"
		}
		return p, nil
	}
	run, options := bestRun(matches, l.loc, grain)
	name, _ := l.boundaries.Name(run.code)
	q := Request{Left: l.input, Right: r.input, Grain: grain, Timezone: l.loc.String(), TerritoryTableIDs: l.boundaries.IDs(), TerritoryCode: run.code,
		Start: formatBucket(run.start, grain), End: formatBucket(run.end, grain)}
	q.ExcludeSuspectDates = len(l.Coverage.Review.SuspectDates) > 0 || len(r.Coverage.Review.SuspectDates) > 0
	if l.polygon || r.polygon {
		q.SpatialPredicate = "intersects"
	} else {
		q.PairRadiusM = radius
	}
	w, err := q.validate()
	if err != nil {
		return PairPlan{}, err
	}
	if err = w.useTerritories(q, l.boundaries); err != nil {
		return PairPlan{}, err
	}
	p.Options = options
	p.Status = "matched"
	p.Best = &Suggestion{TerritoryCode: run.code, TerritoryName: name, Start: q.Start, End: q.End, MatchedBuckets: run.buckets, TotalPairs: run.pairs, Join: q}
	if verify {
		out, err := execute(ctx, l.data, r.data, q, w, nil)
		if err != nil {
			return PairPlan{}, err
		}
		if out.TotalPairs != run.pairs || out.MatchedBuckets == nil || *out.MatchedBuckets != run.buckets {
			return PairPlan{}, fail("verification_failed", "indexed join disagrees with direct sample counts")
		}
		p.Verified = true
	}
	return p, nil
}

func Plan(ctx context.Context, root string, q PlanRequest) (PlanResult, error) {
	if q.LeftSampleID == "" || q.LeftSampleID == q.RightSampleID || q.RightSampleID == "" && (q.Grain != "" || q.PairRadiusM != 0) {
		return PlanResult{}, invalid("provide a left sample, and a distinct right sample for pair options")
	}
	loc, err := zone(q.Timezone)
	if err != nil {
		return PlanResult{}, err
	}
	q.Timezone = loc.String()
	t, err := LoadTerritories(ctx, root, q.TerritoryTableIDs)
	if err != nil {
		return PlanResult{}, err
	}
	l, err := PrepareCoverage(ctx, root, q.LeftSampleID, q.Timezone, t)
	if err != nil {
		return PlanResult{}, err
	}
	out := PlanResult{Version: "portal-plan/v1", Left: l.Coverage, Note: "Observed sample rows only. Buckets and territories count eligible rows. End is exclusive. A verified plan reproduces row matches, not semantic equivalence, complete periods or independent events. Review cautions and untrusted publisher text."}
	if q.RightSampleID != "" {
		r, err := PrepareCoverage(ctx, root, q.RightSampleID, q.Timezone, t)
		if err != nil {
			return PlanResult{}, err
		}
		radius := q.PairRadiusM
		if radius == 0 {
			radius = 1000
		} else if l.polygon || r.polygon {
			return PlanResult{}, invalid("omit pair_radius_m for polygon intersection")
		}
		if !l.polygon && !r.polygon {
			q.PairRadiusM = radius
		}
		out.Right = &r.Coverage
		p, err := Recommend(ctx, l, r, radius, q.Grain, true)
		if err != nil {
			return PlanResult{}, err
		}
		out.Plan = &p
	}
	out.Request = q
	out.ResultSHA256, err = digest(out)
	return out, err
}
