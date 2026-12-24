package portaljoin

import (
	"context"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type IdescatPairRequest struct {
	Left  string `json:"left_capture_id"`
	Right string `json:"right_capture_id"`
}

type CubeCoverage struct {
	DatasetID string                    `json:"dataset_id"`
	CaptureID string                    `json:"capture_id"`
	Title     string                    `json:"title"`
	Selection *portals.IdescatSelection `json:"selection"`
	Cells     int                       `json:"cells"`
	Observed  int                       `json:"observed"`
	Status    map[string]int            `json:"status"`
	Periods   []string                  `json:"periods"`
	Years     []string                  `json:"years"`
	Areas     []string                  `json:"areas"`
	Sources   []portals.Source          `json:"sources"`
}

type CubeMatch struct {
	Pairs        int     `json:"pairs"`
	Years        int     `json:"years,omitempty"`
	Join         Request `json:"join"`
	ResultSHA256 string  `json:"result_sha256"`
}
type IdescatPlan struct {
	Version      string       `json:"version"`
	Left         CubeCoverage `json:"left"`
	Right        CubeCoverage `json:"right"`
	Temporal     CubeMatch    `json:"temporal"`
	Territorial  *CubeMatch   `json:"territorial,omitempty"`
	Combined     *CubeMatch   `json:"combined,omitempty"`
	Note         string       `json:"note"`
	ResultSHA256 string       `json:"result_sha256,omitempty"`
}

type cubeIndex struct {
	input Input
	side  Side
	keys  []keyed
}
type PreparedCube struct {
	coverage                        CubeCoverage
	data                            table
	temporal, territorial, combined cubeIndex
}

func (c *PreparedCube) Coverage() CubeCoverage { return c.coverage }

func (c *PreparedCube) index(ctx context.Context, byYear, byArea bool) (cubeIndex, error) {
	in := Input{FullCube: true, CaptureIDs: []string{c.coverage.CaptureID}}
	q := Request{RequireComplete: true, Limit: 1}
	if byYear {
		q.Grain = "year"
	}
	if byArea {
		switch c.coverage.Selection.Division {
		case "mun":
			q.SameMunicipality = true
		case "at":
			in.MatchFields = []string{"AT_key"}
		case "cat", "com", "prov":
			in.MatchFields = []string{strings.ToUpper(c.coverage.Selection.Division)}
		default:
			return cubeIndex{}, invalid("no reviewed territorial key for this division")
		}
	}
	q.Left, q.Right = in, in
	q.UniquePairs = true
	w, err := q.validate()
	if err != nil {
		return cubeIndex{}, err
	}
	s, k, err := prepare(ctx, c.data, in, q, w)
	return cubeIndex{in, s, k}, err
}

func sortedLabels(values map[string]bool) []string {
	labels := make([]string, 0, len(values))
	for v := range values {
		labels = append(labels, v)
	}
	slices.Sort(labels)
	return labels
}

// PrepareIdescat only reads verified captures. Cache normalized row keys,
// never counts of pairs, across the batch. Spatial and annual comparisons
// have independent eligibility sets.
func PrepareIdescat(ctx context.Context, root, id string) (*PreparedCube, error) {
	budget := byteLimit
	t, err := loadSide(ctx, root, Input{CaptureIDs: []string{id}, FullCube: true}, &budget)
	if err != nil {
		return nil, err
	}
	sel := t.scope.IdescatSelection
	if sel == nil || len(sel.Time) != 1 {
		return nil, invalid("capture an Idescat table with one geographic and one time dimension")
	}
	if cols := t.scope.Query.Columns; len(cols) > 0 && (!slices.Contains(cols, "value") || !slices.Contains(cols, sel.Time[0]) || !slices.Contains(cols, strings.ToUpper(sel.Division))) {
		return nil, invalid("include value, geography and time in the Idescat projection")
	}
	c := &PreparedCube{data: t, coverage: CubeCoverage{DatasetID: sel.Table, Title: t.scope.Title, CaptureID: id, Selection: sel, Cells: len(t.rows), Status: map[string]int{}, Sources: t.scope.Pages[0].Sources}}
	periods, areas := map[string]bool{}, map[string]bool{}
	for _, r := range t.rows {
		if status, ok := r["status"].(string); ok {
			c.coverage.Status[status]++
		}
		if r["value"] == nil {
			continue
		}
		c.coverage.Observed++
		if v, ok := r[sel.Time[0]].(string); ok {
			periods[v] = true
		}
	}
	if c.temporal, err = c.index(ctx, true, false); err != nil {
		return nil, err
	}
	if c.territorial, err = c.index(ctx, false, true); err != nil {
		return nil, err
	}
	if c.combined, err = c.index(ctx, true, true); err != nil {
		return nil, err
	}
	years := map[string]bool{}
	for _, k := range c.temporal.keys {
		years[k.bucket] = true
	}
	field := strings.ToUpper(sel.Division)
	if field == "AT" {
		field = "AT_key"
	}
	for _, k := range c.territorial.keys {
		if v, ok := t.rows[k.index][field].(string); ok {
			areas[v] = true
		}
	}
	c.coverage.Periods = sortedLabels(periods)
	c.coverage.Years = sortedLabels(years)
	c.coverage.Areas = sortedLabels(areas)
	return c, nil
}

func (l *PreparedCube) Compare(ctx context.Context, r *PreparedCube) (IdescatPlan, error) {
	if l == nil || r == nil || l.coverage.DatasetID == r.coverage.DatasetID {
		return IdescatPlan{}, invalid("choose two distinct Idescat tables")
	}
	plan := IdescatPlan{Version: "idescat-plan/v1", Left: l.coverage, Right: r.coverage, Note: "Calendar years are shared labels. Only combined matches also require compatible published areas. CAT identifies all Catalonia. Cell pairs include categories, totals and possibly projections. They do not measure unique events or statistical comparability."}
	match := func(a, b cubeIndex, temporal, area bool) (CubeMatch, error) {
		q := Request{Left: a.input, Right: b.input, RequireComplete: true, Limit: 1, SameMunicipality: area && l.coverage.Selection.Division == "mun"}
		if temporal {
			q.Grain = "year"
		}
		if _, err := q.validate(); err != nil {
			return CubeMatch{}, err
		}
		result, err := executePrepared(ctx, l.data, r.data, q, a.side, b.side, a.keys, b.keys, nil)
		if err != nil {
			return CubeMatch{}, err
		}
		hit := CubeMatch{Pairs: result.TotalPairs, Join: q, ResultSHA256: result.ResultSHA256}
		if result.MatchedBuckets != nil {
			hit.Years = *result.MatchedBuckets
		}
		return hit, nil
	}
	var err error
	if plan.Temporal, err = match(l.temporal, r.temporal, true, false); err != nil {
		return plan, err
	}
	if l.coverage.Selection.Division == r.coverage.Selection.Division {
		area, e := match(l.territorial, r.territorial, false, true)
		if e != nil {
			return plan, e
		}
		both, e := match(l.combined, r.combined, true, true)
		if e != nil {
			return plan, e
		}
		plan.Territorial, plan.Combined = &area, &both
	}
	plan.ResultSHA256, err = digest(plan)
	return plan, err
}

func PlanIdescat(ctx context.Context, root string, q IdescatPairRequest) (IdescatPlan, error) {
	l, err := PrepareIdescat(ctx, root, q.Left)
	if err != nil {
		return IdescatPlan{}, err
	}
	r, err := PrepareIdescat(ctx, root, q.Right)
	if err != nil {
		return IdescatPlan{}, err
	}
	return l.Compare(ctx, r)
}
