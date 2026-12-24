package research

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/peterstace/simplefeatures/geom"
	"math"
	"slices"
	"strconv"
)

// The district vertices are already in ETRS89 / UTM 31N. Use the same
// GRS80 approximation as the inverse in portaljoin for WGS84 sensor points.
// Krüger's series, fourth order, without a datum shift.
func project(lat, lon float64) (float64, float64) {
	const f = 1 / 298.257222101
	const n = f / (2 - f)
	const a = 0.9996 * 6378137 / (1 + n) * (1 + n*n/4 + n*n*n*n/64)
	phi, lam := lat*math.Pi/180, (lon-3)*math.Pi/180
	e := math.Sqrt(f * (2 - f))
	psi := math.Asinh(math.Tan(phi)) - e*math.Atanh(e*math.Sin(phi))
	u := math.Atan2(math.Sinh(psi), math.Cos(lam))
	v := math.Asinh(math.Sin(lam) / math.Hypot(math.Sinh(psi), math.Cos(lam)))
	coeff := [...]float64{n * (.5 + n*(-2.0/3+n*(5.0/16+n*41/180))), n * n * (13.0/48 + n*(-3.0/5+n*557/1440)), n * n * n * (61.0/240 - n*103/140), 49561 * n * n * n * n / 161280}
	x, y := u, v
	for i, c := range coeff {
		k := 2 * float64(i+1)
		x += c * math.Sin(k*u) * math.Cosh(k*v)
		y += c * math.Cos(k*u) * math.Sinh(k*v)
	}
	return 500000 + a*y, a * x
}

type cell struct{ X, Y int }
type grid struct {
	Cells []cell
	IDs   []string
	Index map[cell]int
}

const step = 250
const radius = 500

func opaque(key []byte, kind, value string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(kind + "\x00" + value))
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func makeGrid(b, key []byte) (grid, error) {
	var regions []struct {
		Code  string `json:"Codi_Districte"`
		Shape string `json:"geometria_etrs89"`
	}
	g := grid{Index: map[cell]int{}}
	bad := problem("invalid_boundary", "expected ten distinct Barcelona districts with valid ETRS89 / UTM 31N polygons")
	if json.Unmarshal(b, &regions) != nil || len(regions) != 10 {
		return g, bad
	}
	seen := map[int]bool{}
	for _, d := range regions {
		c, err := strconv.Atoi(d.Code)
		if err != nil || len(d.Code) != 2 || d.Code[0] < '0' || d.Code[0] > '9' || c < 1 || c > 10 || seen[c] {
			return g, bad
		}
		seen[c] = true
		p, err := geom.UnmarshalWKT(d.Shape)
		if err != nil || (!p.IsPolygon() && !p.IsMultiPolygon()) {
			return g, bad
		}
		min, max, ok := p.Envelope().MinMaxXYs()
		if !ok || min.X < 410000 || max.X > 450000 || min.Y < 4560000 || max.Y > 4610000 {
			return g, bad
		}
		shape, err := geom.Prepare(p)
		if err != nil {
			return g, bad
		}
		for x := int(min.X/step) - 1; x <= int(max.X/step); x++ {
			for y := int(min.Y/step) - 1; y <= int(max.Y/step); y++ {
				if _, ok := g.Index[cell{x, y}]; ok {
					continue
				}
				l, b := float64(x*step), float64(y*step)
				box := geom.NewSingleRingPolygonXY(l, b, l+step, b, l+step, b+step, l, b+step, l, b).AsGeometry()
				hit, err := shape.Intersects(box)
				if err != nil {
					return g, bad
				}
				if hit {
					g.Index[cell{x, y}] = 0
					g.Cells = append(g.Cells, cell{x, y})
				}
			}
		}
	}
	if len(g.Cells) == 0 || len(g.Cells) > 4000 {
		return g, bad
	}
	slices.SortFunc(g.Cells, func(a, b cell) int {
		if a.X != b.X {
			return a.X - b.X
		}
		return a.Y - b.Y
	})
	for i, c := range g.Cells {
		g.Index[c] = i
		g.IDs = append(g.IDs, opaque(key, "area", strconv.Itoa(c.X)+","+strconv.Itoa(c.Y)))
	}
	return g, nil
}

type link struct {
	index    int
	distance float64
}

func (g grid) nearby(e, n float64) []link {
	var out []link
	for x := int((e - radius) / step); x <= int((e+radius)/step); x++ {
		for y := int((n - radius) / step); y <= int((n+radius)/step); y++ {
			i, ok := g.Index[cell{x, y}]
			if !ok {
				continue
			}
			d := math.Hypot(e-float64(x*step+step/2), n-float64(y*step+step/2))
			if d <= radius {
				out = append(out, link{i, d})
			}
		}
	}
	return out
}
