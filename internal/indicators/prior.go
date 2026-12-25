package indicators

import (
	"context"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Only upstream changes at shared, usable keys can distinguish two editions.
// Evidence for old values survives partial coverage but cannot date an entire copy.
type PriorEvidence struct {
	Coverage ValueCoverage `json:"coverage"`
	Status   string        `json:"status"`
	Usable   int           `json:"usable_in_all_three"`
	Changed  int           `json:"upstream_changes"`
	Old      int           `json:"matches_previous"`
	Current  int           `json:"matches_current"`
	Neither  int           `json:"matches_neither"`
	Note     string        `json:"note"`
}

func comparePrior(old, current, copy *valueIndex) *PriorEvidence {
	e := &PriorEvidence{Coverage: old.ValueCoverage, Note: "Unmatched keys are relative to the current upstream window. The split uses only changed upstream values with a usable copy on the same key. Check scope, units, clock and methodology before attributing a lag."}
	for key, x := range old.cells {
		y, ok := current.cells[key]
		if !ok {
			e.Coverage.Only++
			continue
		}
		c := copy.cells[key]
		if x == "" || y == "" || c == "" {
			continue
		}
		e.Usable++
		if x == y {
			continue
		}
		e.Changed++
		switch c {
		case x:
			e.Old++
		case y:
			e.Current++
		default:
			e.Neither++
		}
	}
	switch {
	case e.Changed == 0:
		e.Status = "no_comparable_changes"
	case e.Old == e.Changed:
		e.Status = "matches_previous_on_changes"
	case e.Current == e.Changed:
		e.Status = "matches_current_on_changes"
	case e.Neither == e.Changed:
		e.Status = "matches_neither_on_changes"
	default:
		e.Status = "mixed_on_changes"
	}
	return e
}

func priorValues(ctx context.Context, root string, current, copy *valueIndex, side ValueSide, m Measure, keys []ValueKey, left bool, areas *territoryIndex, ids []string, budget *int64) (*valueIndex, error) {
	if len(ids) != len(current.Pages) || current.Pages[0].AccessDate != copy.Pages[0].AccessDate {
		return nil, invalid("match upstream page count and use a common access date for the two current samples")
	}
	fields, err := validateValueFields(m, side, keys, left, areas)
	if err != nil {
		return nil, err
	}
	v := newValueIndex(m.Field)
	var first, prev portals.Result
	for i, id := range ids {
		if !snapshot.DigestPattern.MatchString(id) {
			return nil, invalid("invalid prior sample ID")
		}
		if err := charge(filepath.Join(root, "portal-samples", id+".json"), budget); err != nil {
			return nil, err
		}
		p, err := portals.ReadSample(ctx, root, id)
		if err != nil {
			return nil, err
		}
		// The adapter validates the exact URL against the embedded edition.
		// Old catalog receipts are allowed to differ from today's metadata.
		if len(p.Sources) != 2 || p.Sources[1].URL != current.Pages[i].URL || p.Sources[1].AccessDate >= current.Pages[i].AccessDate {
			return nil, invalid("each prior page must be an earlier capture of the same upstream request")
		}
		var previous *portals.Result
		if i == 0 {
			first = p
			v.Offset = p.Request.Offset
		} else {
			previous = &prev
		}
		if err := validateValuePage(first, p, fields, previous); err != nil {
			return nil, err
		}
		v.More = p.More
		v.Pages = append(v.Pages, p.Sources[1])
		for _, row := range p.Rows {
			if err := v.add(row, m, side, keys, left, areas); err != nil {
				return nil, err
			}
		}
		prev = p
	}
	return v, nil
}
