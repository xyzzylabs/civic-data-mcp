package portaljoin

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

const (
	spaceGeographic = "EPSG:4326"
	spaceUTM        = "EPSG:25831"
)

var (
	spaceEPSG    = regexp.MustCompile(`\b(?:epsg|srid) *([0-9]+)\b`)
	spaceCamel   = regexp.MustCompile(`([a-z])([A-Z])`)
	spaceDecimal = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:[.,][0-9]*)?|[.,][0-9]+)(?:[eE][+-]?[0-9]+)?$`)
	spaceWKT     = regexp.MustCompile(`(?i)^\s*(?:SRID\s*=\s*([0-9]+)\s*;\s*)?POINT\s*\(\s*([^\s,()]+)\s+([^\s,()]+)\s*\)\s*$`)
)

// Pair only axes with the same qualifiers. For instance, origin_lat may
// accompany origin_lon but never destination_lon.
func spaceAxis(name string) (string, string) {
	normalized := catalog.Normalize(spaceCamel.ReplaceAllString(name, "$1 $2"))
	parts := strings.Fields(strings.NewReplacer("utmx", "utm x", "utmy", "utm y").Replace(normalized))
	axis := ""
	for i, s := range parts {
		var token string
		switch s {
		case "lat", "latitude", "latitud":
			token = "lat"
		case "lon", "lng", "long", "longitude", "longitud":
			token = "lon"
		case "x", "easting":
			token = "x"
		case "y", "northing":
			token = "y"
		default:
			continue
		}
		if axis != "" {
			return "", ""
		}
		axis = token
		parts[i] = "#"
	}
	return strings.Join(parts, " "), axis
}

func spaceCRS(hint string) string {
	hint = catalog.Normalize(hint)
	crs := ""
	for _, match := range spaceEPSG.FindAllStringSubmatch(hint, -1) {
		code := "EPSG:" + match[1]
		if code != spaceUTM && code != spaceGeographic || crs != "" && crs != code {
			return "unsupported"
		}
		crs = code
	}
	compact := strings.ReplaceAll(hint, " ", "")
	tokens := " " + hint + " "
	// ED50 and ETRS89 UTM coordinates both lie in the same numeric range.
	if strings.Contains(compact, "ed50") || strings.Contains(compact, "europeandatum1950") || strings.Contains(tokens, " 23031 ") || strings.Contains(tokens, " 32631 ") {
		return "unsupported"
	}
	projected := strings.Contains(tokens, " 25831 ") || strings.Contains(compact, "etrs89") && strings.Contains(compact, "utm31n")
	geographic := strings.Contains(tokens, " 4326 ") || strings.Contains(compact, "wgs84") && !strings.Contains(hint, "utm")
	if (projected || crs == spaceUTM) && (geographic || crs == spaceGeographic) {
		return "unsupported"
	}
	if projected {
		return spaceUTM
	}
	if geographic {
		return spaceGeographic
	}
	return crs
}

func spaceCandidates(rows []Row, fields []Field) []Candidate {
	pairs := map[string]map[string][]string{}
	var out []Candidate
	labels := map[string]string{}
	for _, f := range fields {
		labels[f.Name] = f.Label
		key, axis := spaceAxis(f.Name)
		if axis == "" && f.Label != "" {
			key, axis = spaceAxis(f.Label)
		}
		if axis != "" {
			if pairs[key] == nil {
				pairs[key] = map[string][]string{}
			}
			pairs[key][axis] = append(pairs[key][axis], f.Name)
		}
		if c, ok := spaceSingle(rows, f); ok {
			out = append(out, c)
		}
	}
	for key, p := range pairs {
		for _, axes := range [][2]string{{"lat", "lon"}, {"x", "y"}} {
			a, b := p[axes[0]], p[axes[1]]
			// Avoid an unbounded Cartesian product of repeated aliases.
			if len(a)*len(b) > 16 {
				continue
			}
			for _, first := range a {
				for _, second := range b {
					c := Candidate{Fields: []string{first, second}, CRS: spaceCRS(key + " " + labels[first] + " " + labels[second])}
					if c.CRS == "unsupported" {
						continue
					}
					if axes[0] == "lat" {
						c.Kind = "lat_lon"
						if c.CRS == spaceUTM {
							continue
						}
						c.CRS = spaceGeographic
					} else {
						c.Kind = "easting_northing"
						if c.CRS == "" {
							c.ExplicitOnly = true
							c.Note = "X and Y do not establish a CRS. Select the fields and declare their CRS."
						}
					}
					if len(a) > 1 || len(b) > 1 {
						c.ExplicitOnly = true
						c.Note = "Multiple axes have the same qualifier. Select the intended pair."
					}
					out = append(out, c)
				}
			}
		}
	}
	rank := map[string]int{"lat_lon": 0, "geojson": 1, "location": 2, "lat_lon_text": 3, "wkt": 4, "easting_northing": 5}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.ExplicitOnly != b.ExplicitOnly {
			return !a.ExplicitOnly
		}
		if a.Kind != b.Kind {
			return rank[a.Kind] < rank[b.Kind]
		}
		return strings.Join(a.Fields, "\x00") < strings.Join(b.Fields, "\x00")
	})
	return out
}

func spaceSingle(rows []Row, f Field) (Candidate, bool) {
	c := Candidate{Fields: []string{f.Name}, CRS: spaceGeographic}
	hint := spaceCRS(f.Name + " " + f.Label)
	if hint == "unsupported" {
		return Candidate{}, false
	}
	switch catalog.Normalize(f.Name) {
	case "centre municipal", "lat lon", "lat lng", "latitude longitude", "latitud longitud":
		if hint == spaceUTM {
			return Candidate{}, false
		}
		c.Kind = "lat_lon_text"
		c.Note = "Latitude then longitude, separated by a comma."
		if catalog.Normalize(f.Name) == "centre municipal" {
			c.Note += " A municipal centre is a reference point."
		}
		return c, true
	}
	declared := hint
	bare := false
	for _, r := range rows {
		kind := ""
		switch v := r[f.Name].(type) {
		case map[string]any:
			if v["type"] == "Point" {
				kind = "geojson"
			} else if _, lat := v["latitude"]; lat && v["type"] == nil {
				if _, lon := v["longitude"]; lon {
					kind = "location"
				}
			}
		case string:
			if m := spaceWKT.FindStringSubmatch(v); m != nil {
				kind = "wkt"
				if m[1] != "" {
					srid := "EPSG:" + m[1]
					if srid != spaceGeographic && srid != spaceUTM || declared != "" && declared != srid {
						return Candidate{}, false
					}
					declared = srid
				} else if hint == "" {
					bare = true
				}
			}
		}
		if kind != "" {
			if c.Kind != "" && c.Kind != kind {
				return Candidate{}, false
			}
			c.Kind = kind
		}
	}
	if c.Kind == "wkt" {
		c.CRS = declared
		if bare {
			c.ExplicitOnly = true
			c.CRS = ""
			c.Note = "Bare WKT has no CRS. Confirm its CRS before use."
		}
		return c, true
	}
	if hint == spaceUTM {
		return Candidate{}, false
	}
	if c.Kind != "" {
		return c, true
	}
	if strings.EqualFold(f.Type, "point") {
		c.Kind = "geojson"
		return c, true
	}
	if strings.EqualFold(f.Type, "location") {
		c.Kind = "location"
		return c, true
	}
	return Candidate{}, false
}

func spaceNumber(v any) (float64, string) {
	if v == nil {
		return 0, "missing"
	}
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	case json.Number:
		return spaceNumber(x.String())
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, "missing"
		}
		if len(s) > 80 || !spaceDecimal.MatchString(s) {
			return 0, "invalid"
		}
		var err error
		n, err = strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
		if err != nil {
			return 0, "invalid"
		}
	default:
		return 0, "invalid"
	}
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return 0, "invalid"
	}
	return n, ""
}

// Inputs are already projected by the user. Never fetch omitted columns
// or swap axes to make a coordinate fall inside the regional bounds.
func parseSpace(row Row, c Candidate) (Point, string) {
	if len(c.Fields) == 0 {
		return Point{}, "invalid"
	}
	v := row[c.Fields[0]]
	if v == nil {
		return Point{}, "missing"
	}
	if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
		return Point{}, "missing"
	}
	var x, y any
	switch c.Kind {
	case "lat_lon", "easting_northing":
		if len(c.Fields) != 2 {
			return Point{}, "invalid"
		}
		x, y = v, row[c.Fields[1]]
		if c.Kind == "lat_lon" {
			x, y = y, x
		}
	case "geojson":
		obj, ok := v.(map[string]any)
		crs, declared := obj["crs"]
		if !ok || obj["type"] != "Point" || declared && !portals.GeoJSONWGS84(crs) {
			return Point{}, "invalid"
		}
		xy, ok := obj["coordinates"].([]any)
		if !ok || len(xy) < 2 || len(xy) > 3 {
			return Point{}, "invalid"
		}
		for i, n := range xy {
			switch n.(type) {
			case int, int64, float64, json.Number:
			default:
				return Point{}, "invalid"
			}
			if i == 2 {
				if _, reason := spaceNumber(n); reason != "" {
					return Point{}, "invalid"
				}
			}
		}
		x, y = xy[0], xy[1]
	case "location":
		obj, ok := v.(map[string]any)
		_, declared := obj["crs"]
		if !ok || declared || obj["type"] != nil {
			return Point{}, "invalid"
		}
		x, y = obj["longitude"], obj["latitude"]
	case "lat_lon_text":
		text, _ := v.(string)
		if strings.Count(text, ",") != 1 {
			return Point{}, "invalid"
		}
		y, x, _ = strings.Cut(text, ",")
	case "wkt":
		text, _ := v.(string)
		m := spaceWKT.FindStringSubmatch(text)
		if m == nil || m[1] != "" && c.CRS != "" && "EPSG:"+m[1] != c.CRS {
			return Point{}, "invalid"
		}
		x, y = m[2], m[3]
	default:
		return Point{}, "invalid"
	}
	east, ex := spaceNumber(x)
	north, ey := spaceNumber(y)
	if ex != "" || ey != "" {
		if ex == "invalid" || ey == "invalid" {
			return Point{}, "invalid"
		}
		return Point{}, "missing"
	}
	p := Point{Lat: north, Lon: east}
	switch c.CRS {
	case "":
		if c.ExplicitOnly {
			return Point{}, "unresolved"
		}
		return Point{}, "invalid"
	case spaceUTM:
		if c.Kind != "easting_northing" && c.Kind != "wkt" || east < 100000 || east > 900000 || north < 4000000 || north > 5000000 {
			return Point{}, "invalid"
		}
		p = spaceInverse(east, north)
	case spaceGeographic:
	default:
		return Point{}, "invalid"
	}
	if !(p.Lat >= 40 && p.Lat <= 43.5 && p.Lon > 0 && p.Lon <= 4) {
		return Point{}, "invalid"
	}
	return p, ""
}
