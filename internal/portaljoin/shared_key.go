package portaljoin

import (
	"context"
	"slices"
	"sort"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// A common field spelling across publishers does not establish a common
// code system. Only infer one qualified identifier within one dataset.
func (out *CompatibilityResult) sharedKey(ctx context.Context, root string, q Request) (Result, error) {
	if q.Grain != "" || q.PairRadiusM != 0 || q.SameMunicipality || q.SpatialPredicate != "" || len(q.Left.MatchFields)+len(q.Right.MatchFields) > 0 {
		return Result{}, invalid("shared_key checks one inferred table key. Supply explicit predicates with exact mode")
	}
	// Validate all non-key options before any early review response.
	q.Left.MatchFields = []string{"key"}
	q.Right.MatchFields = []string{"key"}
	if _, err := q.validate(); err != nil {
		return Result{}, err
	}
	var first []string
	var dataset string
	for i, in := range []Input{q.Left, q.Right} {
		var visible []string
		scope, err := scanCSV(ctx, root, in, func(fields, row []string) error {
			if visible == nil {
				visible = slices.Clone(fields)
				if len(in.Columns) > 8 {
					return invalid("project up to eight columns per side")
				}
				_, err := csvPositions(visible, in.Columns)
				return err
			}
			return nil
		})
		if err != nil {
			return Result{}, err
		}
		if i == 0 {
			first = visible
			dataset = scope.DatasetID
			continue
		}
		out.SameDataset = scope.DatasetID == dataset
		for _, field := range visible {
			if len(field) > 256 || !slices.Contains(first, field) {
				continue
			}
			tokens := strings.Fields(catalog.Normalize(spaceCamel.ReplaceAllString(field, "$1 $2")))
			if len(tokens) < 2 {
				continue
			}
			for _, token := range tokens {
				if token == "id" || token == "code" || token == "codi" || token == "codigo" {
					out.CandidateKeys = append(out.CandidateKeys, field)
					break
				}
			}
		}
	}
	sort.Strings(out.CandidateKeys)
	switch {
	case len(out.CandidateKeys) == 0:
		out.Status = "no_common_axis"
		out.Note = "No shared qualified identifier found. Inspect the headers and select match_fields explicitly."
	case !out.SameDataset || len(out.CandidateKeys) != 1:
		out.Status = "needs_review"
		out.Note = "Different dataset IDs or multiple identifiers. Verify the code systems and select match_fields explicitly."
	default:
		q.Left.MatchFields = slices.Clone(out.CandidateKeys)
		q.Right.MatchFields = slices.Clone(out.CandidateKeys)
		return Join(ctx, root, q)
	}
	return Result{}, nil
}
