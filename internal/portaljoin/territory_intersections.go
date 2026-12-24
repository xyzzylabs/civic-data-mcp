package portaljoin

import (
	"context"
	"slices"
)

// Intersections reports the sorted municipal codes intersected by a polygon,
// including boundary-only contacts. This diagnostic never assigns a row to
// a municipality or makes it eligible for a join.
func (t *Territories) Intersections(ctx context.Context, k *keyed) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if k == nil || k.area == nil {
		return nil, invalid("municipal intersection audit requires a polygon")
	}
	codes := []string{}
	err := t.tree.RangeSearch(k.area.box, func(i int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		b := t.boundaries[i]
		// Prepare the crossing feature once for all candidate municipalities.
		hit, err := relateAreas(k.area, Point{}, b.polygon, Point{}, "intersects")
		if err != nil {
			return err
		}
		if hit {
			codes = append(codes, b.code)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(codes)
	return codes, nil
}
