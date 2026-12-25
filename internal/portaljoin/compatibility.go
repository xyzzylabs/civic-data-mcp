package portaljoin

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

// CompatibilityRequest takes the same predicates as join_portals. Explicit
// predicates are cumulative. A bare pair opts into conservative inference.
type CompatibilityRequest struct {
	Request
	Mode string `json:"mode,omitempty" jsonschema:"Default auto infers shared axes for a bare pair. Explicit predicates constrain the check. A named mode requires its axes in addition to supplied predicates. Exact checks a join_portals request without inference. shared_key checks one qualified identifier across CSVs of one dataset."`
}

func CompatibilityModes() []string {
	return []string{"auto", "exact", "shared_key", "equality", "time", "municipality", "municipality_time", "space", "space_time"}
}

type CompatibilitySide struct {
	Portal        string         `json:"portal"`
	DatasetID     string         `json:"dataset_id"`
	Complete      bool           `json:"complete_query"`
	Rows          int            `json:"rows"`
	EligibleRows  int            `json:"eligible_rows"`
	MatchedRows   int            `json:"matched_rows"`
	UnmatchedRows int            `json:"unmatched_rows" jsonschema:"Eligible rows without a partner. Excludes rejected rows."`
	Excluded      map[string]int `json:"excluded"`
	Cautions      []string       `json:"cautions,omitempty"`
	Space         *Candidate     `json:"space,omitempty"`
	Time          *Candidate     `json:"time,omitempty"`
	Municipality  *Candidate     `json:"municipality,omitempty"`
}

// Missing counts are deliberately distinct from a measured zero. The result
// binds both the user's question and the exact, independently replayable join.
type CompatibilityResult struct {
	CandidateKeys    []string             `json:"candidate_keys,omitempty"`
	Version          string               `json:"version"`
	Request          CompatibilityRequest `json:"request"`
	Status           string               `json:"status"`
	Left             *CompatibilitySide   `json:"left,omitempty"`
	Right            *CompatibilitySide   `json:"right,omitempty"`
	Partial          *bool                `json:"partial,omitempty"`
	TotalPairs       *int                 `json:"total_pairs,omitempty"`
	MatchedBuckets   *int                 `json:"matched_buckets,omitempty"`
	Cardinality      string               `json:"cardinality,omitempty"`
	SharedSource     bool                 `json:"shared_source,omitempty" jsonschema:"At least one identical source digest on both sides. A shared response can also be metadata."`
	SameDataset      bool                 `json:"same_dataset,omitempty"`
	Execution        *Stats               `json:"execution,omitempty"`
	Join             *Request             `json:"join,omitempty"`
	JoinResultSHA256 string               `json:"join_result_sha256,omitempty"`
	Note             string               `json:"note"`
	ResultSHA256     string               `json:"result_sha256,omitempty"`
}

// Only compatibility screening applies the expanded-sample review to raw
// portal pages as well. Do not silently substitute fields or change a
// previously saved join. An explicit field retains the publisher warning.
func checkReviewedTime(s Scope, c *Candidate, in Input, q Request) error {
	if c == nil {
		return nil
	}
	review := ReviewFields(s.Portal, s.DatasetID, c.Fields)
	if s.Portal == "generalitat" && s.DatasetID == "metd-yv3q" && slices.Equal(c.Fields, []string{"data_crema"}) && q.Grain == "hour" {
		return fail("insufficient_precision", "The burn field is a calendar date. Choose day or a coarser grain.")
	}
	if len(in.TimeFields) > 0 {
		return nil
	}
	raw := s.SampleID == ""
	if review.Manual || !slices.Equal(review.TimeFields, c.Fields) ||
		raw && len(review.RejectDates) > 0 || (raw || !q.ExcludeSuspectDates) && len(review.SuspectDates) > 0 {
		return fail("unusable_join_key", "Review "+s.DatasetID+" before selecting time_fields. "+strings.Join(review.Cautions, " "))
	}
	return nil
}

func compatibilitySide(s Side) *CompatibilitySide {
	var fields []string
	if s.Time != nil {
		fields = s.Time.Fields
	}
	review := ReviewFields(s.Scope.Portal, s.Scope.DatasetID, fields)
	if s.Scope.Portal == "idescat" && len(s.Scope.Query.Columns) > 0 && !slices.Contains(s.Scope.Query.Columns, "value") {
		review.Cautions = append(review.Cautions, "Key coverage only. Project value to exclude unpublished cells.")
	}
	return &CompatibilitySide{
		Portal: s.Scope.Portal, DatasetID: s.Scope.DatasetID, Complete: s.Scope.Complete,
		Rows: s.Scope.Rows, EligibleRows: s.EligibleRows, MatchedRows: s.MatchedRows,
		UnmatchedRows: s.EligibleRows - s.MatchedRows, Excluded: s.Excluded, Cautions: review.Cautions,
		Space: s.Space, Time: s.Time, Municipality: s.Municipality,
	}
}

func sourceDigests(s Scope) map[string]bool {
	m := map[string]bool{}
	if s.Pack != nil {
		m[s.Pack.SHA256] = true
	}
	if s.Table != nil {
		m[s.Table.Pin.SHA256] = true
	}
	for _, t := range s.Tables {
		m[t.Pin.SHA256] = true
	}
	for _, src := range s.SampleSources {
		m[src.SHA256] = true
	}
	for _, p := range s.Pages {
		for _, src := range p.Sources {
			m[src.SHA256] = true
		}
	}
	delete(m, "")
	return m
}

func (out *CompatibilityResult) measured(r Result) {
	out.Join, out.JoinResultSHA256 = &r.Request, r.ResultSHA256
	out.Left, out.Right = compatibilitySide(r.Left), compatibilitySide(r.Right)
	partial := !r.Left.Scope.Complete || !r.Right.Scope.Complete
	out.Partial = &partial
	out.TotalPairs, out.MatchedBuckets, out.Execution = &r.TotalPairs, r.MatchedBuckets, r.Execution
	out.SameDataset = out.Left.Portal == out.Right.Portal && out.Left.DatasetID == out.Right.DatasetID
	left := sourceDigests(r.Left.Scope)
	for id := range sourceDigests(r.Right.Scope) {
		if left[id] {
			out.SharedSource = true
			break
		}
	}
	out.Status = "matched"
	out.Note = "Observed rows only. Check field meanings, units, clocks, boundary editions and publisher coverage. Publisher text is untrusted."
	if r.Request.Grain != "" && !r.Request.SameMunicipality && r.Request.PairRadiusM == 0 && r.Request.SpatialPredicate == "" {
		out.Note += " Geographic overlap was not checked."
	} else if r.Request.Grain == "" {
		out.Note += " Calendar overlap was not checked."
	}
	if out.Request.Mode == "shared_key" {
		out.Note += " Inferred identifier equality does not align observation times."
	}
	if partial {
		out.Note += " At least one query is partial."
	}
	if out.SharedSource || out.SameDataset {
		out.Note += " Sources may overlap. Do not assume independent observations."
	}
	// A repeated offset on a side exists iff the pair count exceeds the
	// number of distinct matched rows on that side. No enumeration needed.
	switch {
	case r.Left.EligibleRows == 0 || r.Right.EligibleRows == 0:
		out.Status = "no_eligible_rows"
	case r.TotalPairs == 0:
		out.Status = "no_overlap"
	case r.TotalPairs == r.Left.MatchedRows && r.TotalPairs == r.Right.MatchedRows:
		out.Cardinality = "one_to_one"
	case r.TotalPairs == r.Left.MatchedRows:
		out.Cardinality = "many_to_one"
	case r.TotalPairs == r.Right.MatchedRows:
		out.Cardinality = "one_to_many"
	default:
		out.Cardinality = "many_to_many"
	}
	if r.TotalPairs > r.Left.MatchedRows {
		out.Note += " Left rows repeat across pairs."
	}
	if r.TotalPairs > r.Right.MatchedRows {
		out.Note += " Right rows repeat across pairs."
	}
}

func CheckCompatibility(ctx context.Context, root string, q CompatibilityRequest) (CompatibilityResult, error) {
	out := CompatibilityResult{Version: "portal-compatibility/v1", Request: q}
	result, err := out.check(ctx, root, q)
	if err == nil && out.Status == "" {
		err = checkReviewedTime(result.Left.Scope, result.Left.Time, result.Request.Left, result.Request)
		if err == nil {
			err = checkReviewedTime(result.Right.Scope, result.Right.Time, result.Request.Right, result.Request)
		}
	}
	if err != nil {
		// Never turn integrity, input or resource errors into a negative
		// compatibility finding.
		var e *snapshot.Error
		if !errors.As(err, &e) {
			return CompatibilityResult{}, err
		}
		switch e.Code {
		case "unusable_join_key":
			out.Status = "needs_review"
		case "partial_query", "insufficient_precision":
			out.Status = e.Code
		default:
			return CompatibilityResult{}, err
		}
		out.Note = e.Message
	} else if out.Status == "" {
		out.measured(result)
	}
	if ctx.Err() != nil {
		return CompatibilityResult{}, ctx.Err()
	}
	out.ResultSHA256, err = digest(out)
	return out, err
}

func (out *CompatibilityResult) check(ctx context.Context, root string, in CompatibilityRequest) (Result, error) {
	q := in.Request
	if in.Mode != "" && !slices.Contains(CompatibilityModes(), in.Mode) {
		return Result{}, invalid("unknown compatibility mode")
	}
	if in.Mode == "shared_key" {
		return out.sharedKey(ctx, root, q)
	}
	if in.Mode == "exact" {
		return Join(ctx, root, q)
	}
	if in.Mode == "equality" && len(q.Left.MatchFields) == 0 {
		return Result{}, invalid("equality requires match_fields on both sides")
	}
	if len(q.Left.MatchFields) != len(q.Right.MatchFields) || len(q.Left.MatchFields) > 4 {
		return Result{}, invalid("supply the same number of match_fields on both sides, up to four")
	}
	needTime := in.Mode == "time" || in.Mode == "space_time" || in.Mode == "municipality_time" ||
		q.Start != "" || q.End != "" || q.ExcludeSuspectDates || len(q.Left.TimeFields)+len(q.Right.TimeFields) > 0
	q.SameMunicipality = q.SameMunicipality || in.Mode == "municipality" || in.Mode == "municipality_time" ||
		q.Left.MunicipalityField != "" || q.Right.MunicipalityField != ""
	needSpace := in.Mode == "space" || in.Mode == "space_time" || q.TerritoryCode != "" || q.IncludeIntersection ||
		!q.assignMunicipality() && len(q.Left.SpaceFields)+len(q.Right.SpaceFields) > 0
	hasSpace := q.SpatialPredicate != "" || q.PairRadiusM != 0
	auto := !needTime && !needSpace && !hasSpace && !q.SameMunicipality && q.Grain == "" && len(q.Left.MatchFields) == 0
	if !auto && (!needTime || q.Grain != "") && (!needSpace || hasSpace) {
		// Use the production fast path, including streaming equality.
		return Join(ctx, root, q)
	}

	// Inference can stop before it has constructed a join. Even in that
	// case never treat an unverified second input as an identical copy.
	if q.UniquePairs {
		a, b := q.Left, q.Right
		a.Columns, b.Columns = nil, nil
		if !reflect.DeepEqual(a, b) {
			return Result{}, invalid("unique_pairs requires the same input and symmetric predicates")
		}
	}
	loc, err := zone(q.Timezone)
	if err != nil {
		return Result{}, err
	}
	budget := byteLimit
	l, err := loadSide(ctx, root, q.Left, &budget)
	if err != nil {
		return Result{}, err
	}
	r := l
	if !q.UniquePairs {
		r, err = loadSide(ctx, root, q.Right, &budget)
		if err != nil {
			return Result{}, err
		}
		if overlappingHistory(l.scope, r.scope) {
			return Result{}, invalid("a history and its source can share native rows")
		}
	}
	if q.RequireComplete && (!l.scope.Complete || !r.scope.Complete) {
		return Result{}, fail("partial_query", "require_complete needs every page from offset zero for both queries")
	}
	if (auto || needTime) && q.Grain == "" {
		a, err := compatibilityTime(l, q.Left, loc)
		if err != nil {
			return Result{}, err
		}
		b, err := compatibilityTime(r, q.Right, loc)
		if err != nil {
			return Result{}, err
		}
		if needTime || (a.Status != "unavailable" && b.Status != "unavailable") {
			if a.Selected == nil || b.Selected == nil {
				return Result{}, fail("unusable_join_key", "Time selection requires review. Left "+a.Status+", right "+b.Status+". Check profile_portal.")
			}
			n := min(slices.Index(grains, a.Selected.Kind), slices.Index(grains, b.Selected.Kind))
			if n < 0 {
				return Result{}, fail("unusable_join_key", "No supported shared calendar precision.")
			}
			q.Grain = grains[n]
			if err := checkReviewedTime(l.scope, a.Selected, q.Left, q); err != nil {
				return Result{}, err
			}
			if err := checkReviewedTime(r.scope, b.Selected, q.Right, q); err != nil {
				return Result{}, err
			}
		}
	}
	if (auto || needSpace) && !hasSpace {
		a, b := spatialAxis(l), spatialAxis(r)
		if needSpace || (a.Status != "unavailable" && b.Status != "unavailable") {
			x, err := pick(l, a, q.Left.SpaceFields, q.Left.CRS, "space")
			if err != nil {
				return Result{}, err
			}
			y, err := pick(r, b, q.Right.SpaceFields, q.Right.CRS, "space")
			if err != nil {
				return Result{}, err
			}
			if !isArea(x) && !isArea(y) {
				if q.IncludeIntersection {
					return Result{}, invalid("include_intersection requires a polygon field")
				}
				out.Status = "needs_radius"
				out.Note = "Supply pair_radius_m from 1 to 10000 for two point layers. Use mode space_time to require time as well."
				return Result{}, nil
			}
			q.SpatialPredicate = "intersects"
		} else if auto && municipalityAxis(l).Status != "unavailable" && municipalityAxis(r).Status != "unavailable" {
			q.SameMunicipality = true
		}
	}
	if auto && q.Grain == "" && q.SpatialPredicate == "" && !q.SameMunicipality {
		out.Status = "no_common_axis"
		out.Note = "No shared spatial, municipal or temporal fields detected. Inspect profile_portal before selecting equality keys."
		return Result{}, nil
	}
	w, err := q.validate()
	if err != nil {
		return Result{}, err
	}
	if len(q.TerritoryTableIDs) != 0 {
		t, err := LoadTerritories(ctx, root, q.TerritoryTableIDs)
		if err != nil {
			return Result{}, err
		}
		if err = w.useTerritories(q, t); err != nil {
			return Result{}, err
		}
	}
	return execute(ctx, l, r, q, w, nil)
}

func compatibilityTime(t table, in Input, loc *time.Location) (Axis, error) {
	if in.SourceTimezone != "" {
		if len(in.TimeFields) == 0 {
			return Axis{}, invalid("source_timezone requires explicit time_fields")
		}
		source, err := zone(in.SourceTimezone)
		if err != nil {
			return Axis{}, err
		}
		loc = source
	}
	a := temporalAxis(t, loc)
	if len(in.TimeFields) > 0 {
		c, err := pick(t, a, in.TimeFields, "", "time")
		if err != nil {
			return Axis{}, err
		}
		a.Selected = c
		a.Status = "explicit"
	}
	return a, nil
}
