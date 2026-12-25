package tabular

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strconv"

	"github.com/peterstace/simplefeatures/geom"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// geoRecords keeps the publisher's coordinates in one projected column.
// Point profiles may also project two derived axes. No polygon centroid or
// coordinate conversion is implicit. This accepts the RFC 7946 default CRS
// only, rejecting legacy declarations even on nested geometries.
func geoRecords(data []byte, p *snapshot.Profile) (func() ([]string, error), error) {
	bad := fail("schema_changed", "expected a WGS84 GeoJSON FeatureCollection with registered flat properties")
	var collection map[string]json.RawMessage
	if !UniqueJSON(data) || json.Unmarshal(data, &collection) != nil || string(collection["type"]) != `"FeatureCollection"` || collection["crs"] != nil {
		return nil, bad
	}
	d := json.NewDecoder(bytes.NewReader(collection["features"]))
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return nil, bad
	}
	geometry := slices.Index(p.Columns, "geometry")
	lat, lon := slices.Index(p.Columns, p.Latitude), slices.Index(p.Columns, p.Longitude)
	if geometry < 0 || (lat < 0) != (lon < 0) {
		return nil, bad
	}
	var props []string
	var positions []int
	for i, k := range p.Columns {
		if i != geometry && i != lat && i != lon {
			props = append(props, k)
			positions = append(positions, i)
		}
	}
	family := ""
	return func() ([]string, error) {
		if !d.More() {
			if tok, err := d.Token(); err != nil || tok != json.Delim(']') {
				return nil, bad
			}
			return nil, io.EOF
		}
		var feature map[string]json.RawMessage
		if d.Decode(&feature) != nil || string(feature["type"]) != `"Feature"` || feature["crs"] != nil || feature["geometry"] == nil {
			return nil, bad
		}
		// Apply the same strict scalar, null, field and number policies as
		// for flat JSON packs. An ID outside properties is metadata only.
		next, err := records(append(append([]byte{'['}, feature["properties"]...), ']'), props, true)
		if err != nil {
			return nil, bad
		}
		cells, err := next()
		if err != nil {
			return nil, bad
		}
		row := make([]string, len(p.Columns))
		for i, v := range cells {
			row[positions[i]] = v
		}
		raw := feature["geometry"]
		if string(raw) == "null" {
			return row, nil
		}
		var obj map[string]any
		if len(raw) > 384<<10 || json.Unmarshal(raw, &obj) != nil {
			return nil, bad
		}
		if _, ok := obj["crs"]; ok {
			return nil, bad
		}
		kind, _ := obj["type"].(string)
		depth, ok := map[string]int{"Point": 0, "Polygon": 2, "MultiPolygon": 3}[kind]
		if !ok || !geoCoordinates(obj["coordinates"], depth) {
			return nil, bad
		}
		if kind == "MultiPolygon" {
			kind = "Polygon"
		}
		if family != "" && family != kind || lat >= 0 && kind != "Point" {
			return nil, bad
		}
		family = kind
		if kind == "Polygon" {
			if g, err := geom.UnmarshalGeoJSON(raw); err != nil || g.IsEmpty() {
				return nil, bad
			}
		}
		if lat >= 0 {
			xy := obj["coordinates"].([]any)
			row[lon] = strconv.FormatFloat(xy[0].(float64), 'g', -1, 64)
			row[lat] = strconv.FormatFloat(xy[1].(float64), 'g', -1, 64)
		}
		var compact bytes.Buffer
		if json.Compact(&compact, raw) != nil {
			return nil, bad
		}
		row[geometry] = compact.String()
		return row, nil
	}, nil
}

// Validate every ordinate before decoding into floats. A JSON null must
// never silently become coordinate zero.
func geoCoordinates(value any, depth int) bool {
	a, ok := value.([]any)
	if !ok || len(a) == 0 {
		return false
	}
	if depth > 0 {
		for _, sub := range a {
			if !geoCoordinates(sub, depth-1) {
				return false
			}
		}
		return true
	}
	if len(a) != 2 && len(a) != 3 {
		return false
	}
	for i, coord := range a {
		v, ok := coord.(float64)
		if !ok || i == 0 && math.Abs(v) > 180 || i == 1 && math.Abs(v) > 90 {
			return false
		}
	}
	return true
}
