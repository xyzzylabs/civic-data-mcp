package portaljoin

import (
	"encoding/json"

	"github.com/peterstace/simplefeatures/geom"
)

// A nil area denotes the accompanying point. Keep the polygon on the
// prepared side for both point-in-polygon join orders.
func relateAreas(a *area, ap Point, b *area, bp Point, predicate string) (bool, error) {
	if a == nil && b == nil {
		return false, invalid("a spatial predicate requires at least one polygon")
	}
	if a == nil {
		a, b, bp = b, nil, ap
		switch predicate {
		case "within":
			predicate = "contains"
		case "contains":
			predicate = "within"
		case "covered_by":
			predicate = "covers"
		case "covers":
			predicate = "covered_by"
		}
	}
	var other geom.Geometry
	if b != nil {
		other = b.shape
	} else {
		if !(bp.Lat >= 40 && bp.Lat <= 43.5 && bp.Lon > 0 && bp.Lon <= 4) {
			return false, invalid("invalid point for polygon predicate")
		}
		other = geom.NewPointXY(bp.Lon, bp.Lat).AsGeometry()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.prepared == nil {
		p, err := geom.Prepare(a.shape)
		if err != nil {
			return false, fail("geometry_error", "could not prepare polygon")
		}
		a.prepared = &p
	}
	result, err := areaTest(a.prepared, other, predicate)
	if err != nil {
		return false, fail("geometry_error", "could not evaluate polygon relation")
	}
	return result, nil
}

func areaTest(p *geom.PreparedGeometry, g geom.Geometry, predicate string) (bool, error) {
	switch predicate {
	case "intersects":
		return p.Intersects(g)
	case "contains":
		return p.Contains(g)
	case "covers":
		return p.Covers(g)
	case "within":
		if g.IsPoint() {
			return false, nil
		}
		return p.Within(g)
	case "covered_by":
		if g.IsPoint() {
			return false, nil
		}
		return p.CoveredBy(g)
	case "overlaps":
		if g.IsPoint() {
			return false, nil
		}
		return p.Overlaps(g)
	case "touches", "boundary_intersects":
		if g.IsPoint() {
			covered, err := p.Covers(g)
			if err != nil || !covered {
				return false, err
			}
			inside, err := p.Contains(g)
			return !inside, err
		}
		if predicate == "touches" {
			return p.Touches(g)
		}
		// The centre of the DE-9IM matrix is the intersection of the two
		// boundaries. It can be non-empty even when the interiors overlap.
		matrix, err := p.Relate(g)
		if err != nil {
			return false, err
		}
		return matrix[4] != 'F', nil
	default:
		return false, invalid("unknown polygon predicate")
	}
}

func areaIntersection(a, b *area) (json.RawMessage, error) {
	return areaOverlay(a, b, false)
}

func areaBoundaryIntersection(a, b *area) (json.RawMessage, error) {
	return areaOverlay(a, b, true)
}

func areaOverlay(a, b *area, boundaries bool) (json.RawMessage, error) {
	if a == nil || b == nil {
		return nil, invalid("two polygons are required for an overlay")
	}
	x, y := a.shape, b.shape
	if boundaries {
		x, y = x.Boundary(), y.Boundary()
	}
	intersection, err := geom.Intersection(x, y)
	if err != nil || intersection.IsEmpty() {
		return nil, fail("geometry_error", "could not construct a nonempty intersection for a matching pair")
	}
	return intersection.ForceCCW().MarshalJSON()
}

func areaPointIntersection(p Point) (json.RawMessage, error) {
	return geom.NewPointXY(p.Lon, p.Lat).AsGeometry().MarshalJSON()
}
