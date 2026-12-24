package portaljoin

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/peterstace/simplefeatures/geom"
	"github.com/peterstace/simplefeatures/rtree"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// GeoJSON geometries use longitude then latitude. WKT requires an explicit
// reference from the field, its SRID prefix, or the caller. Matching uses
// only planar XY. A third (height) coordinate is checked and discarded.
const (
	maxAreaVertices = 100_000
	maxAreaRings    = 2048
	maxAreaText     = 8 << 20
)

type area struct {
	shape    geom.Geometry
	box      rtree.Box
	vertices int
	// The prepared index is built only when a bounding box pair survives.
	// Its internal caches are mutable, so guard evaluation as well as setup.
	mu       sync.Mutex
	prepared *geom.PreparedGeometry
}

var areaWKT = regexp.MustCompile(`(?i)^(?:SRID\s*=\s*([0-9]+)\s*;\s*)?((?:MULTI)?POLYGON)\b`)

func areaObject(value any) Row {
	switch v := value.(type) {
	case Row:
		return v
	case string:
		s := strings.TrimSpace(v)
		if len(s) == 0 || len(s) > maxAreaText || s[0] != '{' || !tabular.UniqueJSON([]byte(s)) {
			return nil
		}
		var obj Row
		if json.Unmarshal([]byte(s), &obj) == nil {
			return obj
		}
	}
	return nil
}

func areaCandidates(rows []Row, fields []Field) []Candidate {
	var out []Candidate
	for _, f := range fields {
		if c, ok := areaCandidate(rows, f); ok {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Fields[0] < out[j].Fields[0] })
	return out
}

func areaCandidate(rows []Row, f Field) (Candidate, bool) {
	hint := spaceCRS(f.Name + " " + f.Label)
	if hint == "unsupported" {
		return Candidate{}, false
	}
	c := Candidate{Fields: []string{f.Name}}
	bare := false
	srid := hint
	for _, r := range rows {
		v := r[f.Name]
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if len(s) < 7 {
				continue
			}
			switch s[0] {
			case 'p', 'P', 'm', 'M', 's', 'S':
				m := areaWKT.FindStringSubmatch(s)
				if m == nil {
					continue
				}
				if c.Kind == "polygon" {
					return Candidate{}, false
				}
				c.Kind = "wkt_polygon"
				if m[1] != "" {
					crs := "EPSG:" + m[1]
					if crs != spaceGeographic && crs != spaceUTM || srid != "" && srid != crs {
						return Candidate{}, false
					}
					srid = crs
				} else if hint == "" {
					bare = true
				}
				continue
			case '{':
			default:
				continue
			}
		}
		obj := areaObject(v)
		if obj["type"] == "Polygon" || obj["type"] == "MultiPolygon" {
			if c.Kind == "wkt_polygon" {
				return Candidate{}, false
			}
			c.Kind = "polygon"
		}
	}
	if c.Kind == "" && (strings.EqualFold(f.Type, "polygon") || strings.EqualFold(f.Type, "multipolygon")) {
		c.Kind = "polygon"
	}
	switch c.Kind {
	case "polygon":
		if hint == spaceUTM {
			return Candidate{}, false
		}
		c.CRS = spaceGeographic
	case "wkt_polygon":
		c.CRS = srid
		if bare {
			// A per-row SRID cannot establish the CRS of its untagged peers.
			if srid != "" {
				return Candidate{}, false
			}
			c.ExplicitOnly = true
			c.Note = "Bare WKT has no CRS. Confirm its CRS before use."
		}
	default:
		return Candidate{}, false
	}
	return c, true
}

func parseArea(r Row, c Candidate) (*area, string) {
	if len(c.Fields) != 1 {
		return nil, "invalid"
	}
	v := r[c.Fields[0]]
	if v == nil {
		return nil, "missing"
	}
	if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
		return nil, "missing"
	}
	var g geom.Geometry
	switch c.Kind {
	case "polygon":
		obj := areaObject(v)
		if crs, ok := obj["crs"]; c.CRS != spaceGeographic || ok && !portals.GeoJSONWGS84(crs) {
			return nil, "invalid"
		}
		var ok bool
		g, ok = areaGeoJSON(obj)
		if !ok {
			return nil, "invalid"
		}
	case "wkt_polygon":
		s, _ := v.(string)
		s = strings.TrimSpace(s)
		m := areaWKT.FindStringSubmatchIndex(s)
		if len(s) > maxAreaText || m == nil || strings.Count(s, ",") >= maxAreaVertices {
			return nil, "invalid"
		}
		if m[2] >= 0 && c.CRS != "" && c.CRS != "EPSG:"+s[m[2]:m[3]] {
			return nil, "invalid"
		}
		var err error
		g, err = geom.UnmarshalWKT(s[m[4]:], geom.NoValidate{})
		if err != nil {
			return nil, "invalid"
		}
	default:
		return nil, "invalid"
	}
	return checkedArea(g, c.CRS)
}

// Decode the nested arrays directly. Decoding null into float64 via
// encoding/json would silently turn a missing ordinate into a zero.
func areaGeoJSON(obj Row) (geom.Geometry, bool) {
	input, ok := obj["coordinates"].([]any)
	if !ok {
		return geom.Geometry{}, false
	}
	switch obj["type"] {
	case "Polygon":
		input = []any{input}
	case "MultiPolygon":
	default:
		return geom.Geometry{}, false
	}
	if len(input) == 0 || len(input) > maxAreaRings {
		return geom.Geometry{}, false
	}
	polygons := make([]geom.Polygon, 0, len(input))
	vertices, ringCount := 0, 0
	for _, component := range input {
		rings, _ := component.([]any)
		ringCount += len(rings)
		if len(rings) == 0 || ringCount > maxAreaRings {
			return geom.Geometry{}, false
		}
		lines := make([]geom.LineString, 0, len(rings))
		for _, ring := range rings {
			points, _ := ring.([]any)
			vertices += len(points)
			if len(points) < 4 || vertices > maxAreaVertices {
				return geom.Geometry{}, false
			}
			flat := make([]float64, 0, len(points)*2)
			for _, point := range points {
				xy, _ := point.([]any)
				if len(xy) < 2 || len(xy) > 3 {
					return geom.Geometry{}, false
				}
				for i, val := range xy {
					switch val.(type) {
					case float64, json.Number, int, int64:
					default:
						return geom.Geometry{}, false
					}
					n, status := spaceNumber(val)
					if status != "" {
						return geom.Geometry{}, false
					}
					if i < 2 {
						flat = append(flat, n)
					}
				}
			}
			lines = append(lines, geom.NewLineStringXY(flat...))
		}
		polygons = append(polygons, geom.NewPolygon(lines))
	}
	if obj["type"] == "Polygon" {
		return polygons[0].AsGeometry(), true
	}
	return geom.NewMultiPolygon(polygons).AsGeometry(), true
}

func checkedArea(g geom.Geometry, crs string) (*area, string) {
	if !g.IsPolygon() && !g.IsMultiPolygon() || g.IsEmpty() {
		return nil, "invalid"
	}
	// Reject empty components even if some other component is non-empty.
	g = g.Force2D()
	rings, vertices := 0, 0
	for _, part := range g.Dump() {
		p := part.MustAsPolygon()
		rings += p.NumRings()
		if p.IsEmpty() || rings > maxAreaRings {
			return nil, "invalid"
		}
		for _, seq := range p.Coordinates() {
			vertices += seq.Length()
			if seq.Length() < 4 || vertices > maxAreaVertices {
				return nil, "invalid"
			}
		}
	}
	if crs == "" {
		if g.Validate() != nil {
			return nil, "invalid"
		}
		return nil, "unresolved"
	}
	if crs == spaceUTM {
		box, ok := g.Envelope().AsBox()
		if !ok || box.MinX < 100000 || box.MaxX > 900000 || box.MinY < 4000000 || box.MaxY > 5000000 {
			return nil, "invalid"
		}
		if g.Validate() != nil {
			return nil, "invalid"
		}
		g = g.TransformXY(func(xy geom.XY) geom.XY {
			p := spaceInverse(xy.X, xy.Y)
			return geom.XY{X: p.Lon, Y: p.Lat}
		})
	} else if crs != spaceGeographic {
		return nil, "invalid"
	}
	box, ok := g.Envelope().AsBox()
	if !ok || !(box.MinX > 0 && box.MaxX <= 4 && box.MinY >= 40 && box.MaxY <= 43.5) || g.Validate() != nil || !(g.Area() > 0) {
		return nil, "invalid"
	}
	return &area{shape: g, box: box, vertices: vertices}, ""
}
