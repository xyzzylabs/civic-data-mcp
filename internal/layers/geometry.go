package layers

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

// Area is either a WGS84 search circle (metres), one district, or unrestricted.
// Call SetDistrict with the geometry of the selected district before testing it.
type Area struct {
	Lat, Lon, Radius float64
	District         string
	shape            districtShape
}

func (a *Area) Active() bool { return a.Radius != 0 || a.District != "" || len(a.shape) != 0 }

func (a *Area) SetDistrict(geojson string) error {
	if a.Radius != 0 {
		return errors.New("select a circle or a district")
	}
	var err error
	a.shape, err = readShape(geojson)
	return err
}

type xy struct{ x, y float64 }
type edge struct{ p, q xy }
type districtShape [][]areaRing

// Bin edges by latitude for repeated point-in-polygon tests on observations.
// Polygon operations use the straight lon/lat segments supplied by the source.
type areaRing struct {
	lo, hi xy
	edges  []edge
	bands  [64][]int
}

func (r *areaRing) band(y float64) int {
	return min(len(r.bands)-1, max(0, int((y-r.lo.y)/(r.hi.y-r.lo.y)*float64(len(r.bands)))))
}

func (p xy) local() bool { return p.x >= 2 && p.x <= 3 && p.y >= 41 && p.y <= 42 }

func readShape(s string) (districtShape, error) {
	var g struct {
		Type        string
		Coordinates json.RawMessage
	}
	invalid := errors.New("invalid district geometry")
	if json.Unmarshal([]byte(s), &g) != nil {
		return nil, invalid
	}
	var coords [][][][]float64
	switch g.Type {
	case "Polygon":
		coords = make([][][][]float64, 1)
		if json.Unmarshal(g.Coordinates, &coords[0]) != nil {
			return nil, invalid
		}
	case "MultiPolygon":
		if json.Unmarshal(g.Coordinates, &coords) != nil {
			return nil, invalid
		}
	default:
		return nil, invalid
	}
	if len(coords) == 0 {
		return nil, invalid
	}
	shape := make(districtShape, len(coords))
	for i, polygon := range coords {
		if len(polygon) == 0 {
			return nil, invalid
		}
		shape[i] = make([]areaRing, len(polygon))
		for j, ring := range polygon {
			if len(ring) < 4 {
				return nil, invalid
			}
			r := &shape[i][j]
			var start, prev xy
			var twiceArea float64
			for k, pair := range ring {
				if len(pair) != 2 {
					return nil, invalid
				}
				p := xy{pair[0], pair[1]}
				if !p.local() {
					return nil, invalid
				}
				if k == 0 {
					start, prev, r.lo, r.hi = p, p, p, p
					continue
				}
				r.lo = xy{min(r.lo.x, p.x), min(r.lo.y, p.y)}
				r.hi = xy{max(r.hi.x, p.x), max(r.hi.y, p.y)}
				twiceArea += (prev.x-start.x)*(p.y-start.y) - (prev.y-start.y)*(p.x-start.x)
				if p != prev {
					r.edges = append(r.edges, edge{prev, p})
				}
				prev = p
			}
			if prev != start || twiceArea == 0 {
				return nil, invalid
			}
			for k, e := range r.edges {
				lo, hi := r.band(min(e.p.y, e.q.y)-angleTol), r.band(max(e.p.y, e.q.y)+angleTol)
				for n := lo; n <= hi; n++ {
					r.bands[n] = append(r.bands[n], k)
				}
			}
		}
	}
	return shape, nil
}

const angleTol = 1e-12

// Sign of the oriented area with a tolerance of roughly 0.1 micrometres.
func (e edge) side(p xy) int {
	dx, dy := e.q.x-e.p.x, e.q.y-e.p.y
	v := dx*(p.y-e.p.y) - dy*(p.x-e.p.x)
	if math.Abs(v) <= angleTol*(math.Abs(dx)+math.Abs(dy)) {
		return 0
	}
	if v < 0 {
		return -1
	}
	return 1
}

func (e edge) crosses(f edge) bool {
	if max(e.p.x, e.q.x)+angleTol < min(f.p.x, f.q.x) || max(f.p.x, f.q.x)+angleTol < min(e.p.x, e.q.x) ||
		max(e.p.y, e.q.y)+angleTol < min(f.p.y, f.q.y) || max(f.p.y, f.q.y)+angleTol < min(e.p.y, e.q.y) {
		return false
	}
	return e.side(f.p)*e.side(f.q) <= 0 && f.side(e.p)*f.side(e.q) <= 0
}

func (r *areaRing) test(p xy) (inside, boundary bool) {
	if p.x < r.lo.x-angleTol || p.x > r.hi.x+angleTol || p.y < r.lo.y-angleTol || p.y > r.hi.y+angleTol {
		return false, false
	}
	for _, i := range r.bands[r.band(p.y)] {
		e := r.edges[i]
		side := e.side(p)
		if side == 0 && e.crosses(edge{p, p}) {
			return true, true
		}
		// Half-open vertical range counts a vertex only once on a ray crossing.
		if (e.p.y > p.y) != (e.q.y > p.y) && (side > 0) == (e.q.y > e.p.y) {
			inside = !inside
		}
	}
	return inside, false
}

func (s districtShape) contains(p xy) bool {
	for _, poly := range s {
		inside, on := poly[0].test(p)
		if on {
			return true
		}
		if !inside {
			continue
		}
		for i := 1; i < len(poly); i++ {
			inHole, on := poly[i].test(p)
			if on {
				return true
			}
			if inHole {
				inside = false
				break
			}
		}
		if inside {
			return true
		}
	}
	return false
}

// Use the same mean-latitude equirectangular approximation as query_spatial.
// Interpolate linearly between projected endpoints when testing segments.
func (a *Area) project(p xy) xy {
	const rad = math.Pi / 180
	return xy{6371000 * ((p.x - a.Lon) * rad * math.Cos((p.y+a.Lat)*rad/2)), 6371000 * ((p.y - a.Lat) * rad)}
}

func (a *Area) Contains(lat, lon float64) bool {
	if !(lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180) {
		return false
	}
	if !a.Active() {
		return true
	}
	p := xy{lon, lat}
	if a.Radius != 0 {
		v := a.project(p)
		return math.Hypot(v.x, v.y) <= a.Radius
	}
	return a.shape.contains(p)
}

func (a *Area) touches(e edge) bool {
	p, q := a.project(e.p), a.project(e.q)
	dx, dy := q.x-p.x, q.y-p.y
	t := 0.0
	if den := dx*dx + dy*dy; den > 0 {
		t = max(0, min(1, -(p.x*dx+p.y*dy)/den))
	}
	return math.Hypot(p.x+t*dx, p.y+t*dy) <= a.Radius+1e-8
}

func (s districtShape) anyEdge(test func(edge) bool) bool {
	for _, poly := range s {
		for i := range poly {
			for _, e := range poly[i].edges {
				if test(e) {
					return true
				}
			}
		}
	}
	return false
}

// Road tests the entire longitude,latitude polyline, including segments
// crossing a boundary with both endpoints outside. Validate even after a hit.
func (a *Area) Road(coords string) (bool, error) {
	fields := strings.Split(coords, ",")
	invalid := errors.New("invalid road coordinates")
	if len(fields) < 4 || len(fields)%2 != 0 || strings.ContainsAny(coords, "_xX") {
		return false, invalid
	}
	var prev xy
	hit := false
	for i := 0; i < len(fields); i += 2 {
		lon, errX := strconv.ParseFloat(strings.TrimSpace(fields[i]), 64)
		lat, errY := strconv.ParseFloat(strings.TrimSpace(fields[i+1]), 64)
		p := xy{lon, lat}
		if errX != nil || errY != nil || !p.local() {
			return false, invalid
		}
		if i == 0 {
			hit = a.Contains(lat, lon)
		} else if !hit {
			segment := edge{prev, p}
			if a.Radius != 0 {
				hit = a.touches(segment)
			} else {
				hit = a.shape.anyEdge(segment.crosses)
			}
		}
		prev = p
	}
	return hit, nil
}

// Intersects tests district records against a circle. With a district
// selector the caller should compare district codes directly.
func (a *Area) Intersects(geojson string) (bool, error) {
	if a.District != "" || len(a.shape) > 0 {
		return false, errors.New("compare district codes when selecting a district")
	}
	shape, err := readShape(geojson)
	if err != nil {
		return false, err
	}
	return !a.Active() || shape.contains(xy{a.Lon, a.Lat}) || shape.anyEdge(a.touches), nil
}
