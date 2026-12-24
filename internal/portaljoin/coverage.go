package portaljoin

import (
	"context"
	"slices"
	"sort"
	"time"
)

// Coverage describes the projected sample, never the unobserved remainder.
// Buckets and territories count only rows usable by the planner. SpaceRows and
// TimeRows are independent parser counts before review and containment.
type Coverage struct {
	LocatedRows   int              `json:"located_rows"`
	SpatialCounts map[string]int   `json:"spatial_counts,omitempty"`
	TimeCounts    map[string]int   `json:"time_counts,omitempty"`
	Scope         Scope            `json:"scope"`
	Review        Review           `json:"review"`
	Status        string           `json:"status"`
	SpaceRows     int              `json:"space_rows"`
	TimeRows      int              `json:"time_rows"`
	JointRows     int              `json:"joint_rows"`
	EligibleRows  int              `json:"eligible_rows"`
	Excluded      map[string]int   `json:"excluded"`
	Grain         string           `json:"grain,omitempty"`
	Start         string           `json:"start,omitempty"`
	End           string           `json:"end,omitempty"`
	Buckets       map[string]int   `json:"buckets,omitempty"`
	Territories   []MunicipalCount `json:"territories,omitempty"`
}
type MunicipalCount struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Rows int    `json:"rows"`
}
type locatedRow struct {
	key  keyed
	code string
	at   time.Time
}
type PreparedCoverage struct {
	Coverage   Coverage
	data       table
	input      Input
	loc        *time.Location
	boundaries *Territories
	locations  []locatedRow
	polygon    bool
}

// Calendar arithmetic respects short and long local days and both occurrences
// of a repeated hour. No synthetic observations are created for missing labels.
func nextPeriod(at time.Time, grain string) time.Time {
	switch grain {
	case "year":
		return at.AddDate(1, 0, 0)
	case "quarter", "semester":
		return at.AddDate(0, intervals[grain].months, 0)
	case "month":
		return at.AddDate(0, 1, 0)
	case "day":
		return at.AddDate(0, 0, 1)
	default:
		return at.Add(time.Hour)
	}
}

func PrepareCoverage(ctx context.Context, root, id, timezone string, t *Territories) (*PreparedCoverage, error) {
	loc, err := zone(timezone)
	if err != nil {
		return nil, err
	}
	if id == "" || t == nil {
		return nil, invalid("provide a sample and verified territories")
	}
	budget := byteLimit
	data, err := loadSide(ctx, root, Input{SampleID: id}, &budget)
	if err != nil {
		return nil, err
	}
	return measure(ctx, data, loc, t)
}

func measure(ctx context.Context, data table, loc *time.Location, t *Territories) (*PreparedCoverage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scope := data.scope
	p := &PreparedCoverage{data: data, loc: loc, boundaries: t, input: Input{SampleID: scope.SampleID}}
	c := &p.Coverage
	c.Scope = scope
	c.Excluded = map[string]int{}
	c.Buckets = map[string]int{}
	space, clock := spatialAxis(data), temporalAxis(data, loc)
	if space.Selected != nil {
		c.SpaceRows = space.Selected.Valid
	}
	selected := clock.Selected
	if selected == nil && len(clock.Candidates) == 1 {
		candidate := clock.Candidates[0]
		c.TimeRows = candidate.Valid
		c.Review = ReviewFields(scope.Portal, scope.DatasetID, candidate.Fields)
		// Reviewed DUN campaign years are safe at annual precision only.
		if scope.Portal == "generalitat" && scope.DatasetID == "iqpi-zasj" && slices.Equal(candidate.Fields, []string{"campanya"}) && candidate.Kind == "year" && candidate.Valid > 0 {
			selected = &candidate
		}
	}
	if selected != nil {
		c.Review = ReviewFields(scope.Portal, scope.DatasetID, selected.Fields)
		c.TimeRows = selected.Valid
	}
	manual := selected == nil || space.Selected == nil || c.Review.Manual
	if manual {
		c.Status = "needs_review"
	}
	spatial := Side{Scope: scope, Space: space.Selected}
	temporal := Side{Scope: scope, Time: selected}
	p.polygon = isArea(spatial.Space)
	if selected != nil && !c.Review.Manual {
		c.Grain = selected.Kind
		p.input.TimeFields = selected.Fields
	}
	if spatial.Space != nil {
		p.input.SpaceFields = spatial.Space.Fields
	}
	q := Request{Grain: c.Grain}
	w := window{loc: loc, rejectDates: c.Review.RejectDates, suspectDates: c.Review.SuspectDates}
	c.SpatialCounts = map[string]int{}
	c.TimeCounts = map[string]int{}
	towns := map[string]int{}
	var first, last time.Time
	vertices := 0
	for i, r := range data.rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		k, why := spatial.key(r, q, w, loc, nil)
		var code, territoryIssue string
		if why == "" && spatial.Space != nil {
			if k.area != nil {
				vertices += k.area.vertices
				if vertices > 2000000 {
					return nil, fail("budget_exceeded", "more than two million polygon vertices on one side")
				}
			}
			var err error
			code, territoryIssue, err = t.locate(ctx, &k)
			if err != nil {
				return nil, err
			}
			if territoryIssue == "" {
				c.LocatedRows++
				c.SpatialCounts[code]++
			}
		}
		if c.Grain != "" {
			stamp, issue := temporal.key(r, q, w, loc, nil)
			if issue == "" {
				k.bucket = stamp.bucket
				c.TimeCounts[k.bucket]++
			}
			if why == "" {
				why = issue
			}
		}
		if manual {
			why = "needs_review"
		}
		if why != "" {
			c.Excluded[why]++
			continue
		}
		c.JointRows++
		if territoryIssue != "" {
			c.Excluded[territoryIssue]++
			continue
		}
		at, err := parseBucket(k.bucket, c.Grain, loc)
		if err != nil {
			return nil, invalid("invalid bucket in sample")
		}
		at = at.In(loc)
		if first.IsZero() || at.Before(first) {
			first = at
		}
		if last.IsZero() || at.After(last) {
			last = at
		}
		k.index = i
		p.locations = append(p.locations, locatedRow{k, code, at})
		towns[code]++
		c.Buckets[k.bucket]++
		c.EligibleRows++
	}
	if manual {
		return p, nil
	}
	if c.EligibleRows == 0 {
		c.Status = "no_eligible_rows"
		return p, nil
	}
	c.Status = "ready"
	c.Start = formatBucket(first, c.Grain)
	c.End = formatBucket(nextPeriod(last, c.Grain), c.Grain)
	for code, n := range towns {
		name, _ := t.Name(code)
		c.Territories = append(c.Territories, MunicipalCount{code, name, n})
	}
	sort.Slice(c.Territories, func(i, j int) bool { return c.Territories[i].Code < c.Territories[j].Code })
	return p, nil
}
