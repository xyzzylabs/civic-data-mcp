package resources

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/peterstace/simplefeatures/geom"
	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

var layerPredicates = []string{"intersects", "contains", "within", "covers", "covered_by", "overlaps", "touches", "within_distance"}

type JoinLayersQuery struct {
	IndexID       string   `json:"index_id"`
	LeftDataset   string   `json:"left_dataset_id"`
	LeftResource  string   `json:"left_resource_id,omitempty"`
	LeftColumns   []string `json:"left_columns,omitempty"`
	RightDataset  string   `json:"right_dataset_id,omitempty" jsonschema:"Choose a second readable layer or a right_capture_id, never both."`
	RightResource string   `json:"right_resource_id,omitempty"`
	RightColumns  []string `json:"right_columns,omitempty"`
	RightCapture  string   `json:"right_capture_id,omitempty" jsonschema:"One saved CKAN DataStore page. Requires x_field, y_field, and a verified point_epsg."`
	XField        string   `json:"x_field,omitempty"`
	YField        string   `json:"y_field,omitempty"`
	PointEPSG     int      `json:"point_epsg,omitempty" jsonschema:"Caller-declared EPSG for the two point columns, in XY order. No reprojection."`
	Predicate     string   `json:"predicate" jsonschema:"Predicate is evaluated as left relative to right, using planar XY."`
	Radius        float64  `json:"radius_m,omitempty" jsonschema:"Only within_distance in EPSG:25831. More than zero, at most 10000 m."`
	SkipInvalid   bool     `json:"skip_invalid,omitempty" jsonschema:"Exclude invalid geometries explicitly and report their IDs. Default fails on invalid geometry."`
	Offset        int      `json:"offset,omitempty"`
	Limit         int      `json:"limit,omitempty"`
}

type LayerMatch struct {
	Left        string         `json:"left_id"`
	Right       string         `json:"right_id"`
	LeftValues  map[string]any `json:"left_values,omitempty"`
	RightValues map[string]any `json:"right_values,omitempty"`
	Distance    *float64       `json:"distance_m,omitempty"`
}
type JoinLayersResult struct {
	Schema        string          `json:"schema"`
	Request       JoinLayersQuery `json:"request"`
	Left          LayerInfo       `json:"left"`
	Right         LayerInfo       `json:"right"`
	LeftExcluded  []string        `json:"left_excluded_ids"`
	RightExcluded []string        `json:"right_excluded_ids"`
	Total         int             `json:"total"`
	Matches       []LayerMatch    `json:"matches"`
	Next          *int            `json:"next_offset,omitempty"`
	Note          string          `json:"note"`
	Digest        string          `json:"result_sha256,omitempty"`
}

func pointNumber(v any) (float64, bool) {
	var text string
	switch a := v.(type) {
	case json.Number:
		text = a.String()
	case string:
		text = strings.TrimSpace(a)
	case float64:
		return a, !math.IsNaN(a) && !math.IsInf(a, 0)
	default:
		return 0, false
	}
	if len(text) > 64 || strings.ContainsAny(text, "_xXpP") {
		return 0, false
	}
	x, err := strconv.ParseFloat(text, 64)
	return x, err == nil && !math.IsNaN(x) && !math.IsInf(x, 0)
}

// Never infer a CRS from field labels or numeric ranges. The ranges here
// reject impossible coordinates after an explicit declaration.
func points(ctx context.Context, root string, q JoinLayersQuery) (layerData, error) {
	var l layerData
	if q.XField == "" || q.YField == "" || q.XField == q.YField || q.XField == "_id" || q.YField == "_id" || q.RightDataset != "" || q.RightResource != "" || (q.PointEPSG != 25831 && q.PointEPSG != 4326) {
		return l, invalid("supply two distinct point fields and EPSG:25831 or EPSG:4326 for a saved page")
	}
	p, err := portals.Replay(ctx, root, portals.Lookup{ID: q.RightCapture})
	if err != nil {
		return l, err
	}
	if p.Mode != "ckan_datastore" || len(p.Rows) == 0 || len(p.Rows) > 256 || len(p.Sources) == 0 || len(p.Datasets) != 1 {
		return l, invalid("expected nonempty saved DataStore page")
	}
	src := p.Sources[len(p.Sources)-1]
	s := fileprobe.LayerSample{Layer: p.Request.ResourceID, Kind: "points", EPSG: q.PointEPSG, Stop: "capture", SourceSHA: src.SHA256, SourceBytes: int64(src.Bytes)}
	for _, f := range p.Datasets[0].Fields {
		if _, ok := p.Rows[0][f.Name]; ok && f.Name != "_id" && f.Name != "_full_text" {
			s.Columns = append(s.Columns, f.Name)
		}
	}
	if !slices.Contains(s.Columns, q.XField) || !slices.Contains(s.Columns, q.YField) {
		return l, invalid("point fields missing from the capture")
	}
	for _, row := range p.Rows {
		id, ok := row["_id"].(json.Number)
		n, e := id.Int64()
		if !ok || e != nil || n <= 0 || len(s.Features) > 0 && s.Features[len(s.Features)-1].ID >= n {
			return l, invalid("expected ordered numeric _id values")
		}
		x, okX := pointNumber(row[q.XField])
		y, okY := pointNumber(row[q.YField])
		inRange := math.Abs(x) <= 180 && math.Abs(y) <= 90
		if q.PointEPSG == 25831 {
			inRange = x >= 100000 && x <= 900000 && y >= 0 && y <= 10000000
		}
		f := fileprobe.Feature{ID: n, Values: row}
		if okX && okY && inRange {
			f.WKB = geom.NewPointXY(x, y).AsGeometry().AsBinary()
		}
		s.Features = append(s.Features, f)
	}
	l = describeLayer(s)
	l.info.DatasetID = p.Request.DatasetID
	l.info.ResourceID = p.Request.ResourceID
	l.info.SampleSHA = q.RightCapture
	l.info.AccessDate = src.AccessDate
	return l, nil
}

func joinLayers(ctx context.Context, root string, q JoinLayersQuery) (JoinLayersResult, error) {
	var out JoinLayersResult
	if !slices.Contains(layerPredicates, q.Predicate) || q.Predicate == "within_distance" && !(q.Radius > 0 && q.Radius <= 10000) || q.Predicate != "within_distance" && q.Radius != 0 {
		return out, invalid("check predicate and radius_m")
	}
	v, e := load(ctx, root, q.IndexID)
	if e != nil {
		return out, e
	}
	left, e := v.layer(q.LeftDataset, q.LeftResource)
	if e != nil {
		return out, e
	}
	var right layerData
	if q.RightCapture != "" {
		right, e = points(ctx, root, q)
	} else {
		if q.XField != "" || q.YField != "" || q.PointEPSG != 0 {
			return out, invalid("point mapping requires right_capture_id")
		}
		right, e = v.layer(q.RightDataset, q.RightResource)
	}
	if e != nil {
		return out, e
	}
	return matchLayers(ctx, left, right, q)
}

type shape struct {
	index int
	geom  geom.Geometry
	env   geom.Envelope
}

func (l layerData) shapes(ctx context.Context, skip bool) ([]shape, []string, error) {
	var shapes []shape
	excluded := []string{}
	count := 0
	for i := 0; i < l.info.SampleRows; i++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		g, status := l.geometry(i)
		if status != "valid_xy" && status != "cell_center" {
			if !skip {
				return nil, nil, invalid("invalid or missing geometry in sample. Inspect the layer or set skip_invalid explicitly")
			}
			excluded = append(excluded, l.record(i, []string{}).ID)
			continue
		}
		g = g.Force2D()
		count += g.DumpCoordinates().Length()
		if count > 100000 {
			return nil, nil, fail("budget_exceeded", "reduce layer selection below 100000 vertices")
		}
		shapes = append(shapes, shape{i, g, g.Envelope()})
	}
	if len(shapes) == 0 {
		return nil, nil, invalid("no usable geometries")
	}
	return shapes, excluded, nil
}

func relation(p geom.PreparedGeometry, g geom.Geometry, op string) (bool, error) {
	switch op {
	case "intersects":
		return p.Intersects(g)
	case "contains":
		return p.Contains(g)
	case "within":
		return p.Within(g)
	case "covers":
		return p.Covers(g)
	case "covered_by":
		return p.CoveredBy(g)
	case "overlaps":
		return p.Overlaps(g)
	case "touches":
		return p.Touches(g)
	}
	return false, invalid("unknown predicate")
}

func matchLayers(ctx context.Context, l, r layerData, q JoinLayersQuery) (JoinLayersResult, error) {
	out := JoinLayersResult{Schema: "geopackage-join/v1", Request: q, Left: l.info, Right: r.info, Matches: []LayerMatch{},
		Note: "Exact XY predicates on the selected sample only. Raster cells are represented by centers. Matches retain every pair. A missing match does not establish absence beyond these rows."}
	if l.info.EPSG <= 0 || l.info.EPSG != r.info.EPSG || q.Predicate == "within_distance" && l.info.EPSG != 25831 {
		return out, invalid("expected matching verified EPSG codes. Distance requires EPSG:25831")
	}
	if q.RightCapture != "" {
		out.Note += " Right point CRS is caller-declared. Right IDs are DataStore _id values."
	}
	if e := l.columns(q.LeftColumns); e != nil {
		return out, e
	}
	if e := r.columns(q.RightColumns); e != nil {
		return out, e
	}
	left, bad, err := l.shapes(ctx, q.SkipInvalid)
	if err != nil {
		return out, err
	}
	out.LeftExcluded = bad
	right, bad, err := r.shapes(ctx, q.SkipInvalid)
	if err != nil {
		return out, err
	}
	out.RightExcluded = bad
	if q.Offset < 0 || q.Offset > len(left)*len(right) || q.Limit < 0 || q.Limit > 20 {
		return out, invalid("invalid page")
	}
	limit := q.Limit
	if limit == 0 {
		limit = 10
	}
	budget := layerOutputLimit - 256
	meta, _ := json.Marshal(out)
	budget -= len(meta)
	for _, a := range left {
		var p geom.PreparedGeometry
		prepared := false
		for _, b := range right {
			if e := ctx.Err(); e != nil {
				return out, e
			}
			var distance *float64
			if q.Predicate == "within_distance" {
				lower, ok := a.env.Distance(b.env)
				if !ok || lower > q.Radius {
					continue
				}
				d, ok := geom.Distance(a.geom, b.geom)
				if !ok || math.IsNaN(d) || math.IsInf(d, 0) {
					return out, fail("geometry_error", "could not calculate distance")
				}
				if d > q.Radius {
					continue
				}
				distance = &d
			} else {
				if !a.env.Intersects(b.env) {
					continue
				}
				if !prepared {
					p, err = geom.Prepare(a.geom)
					if err != nil {
						return out, fail("geometry_error", "could not prepare layer")
					}
					prepared = true
				}
				yes, e := relation(p, b.geom, q.Predicate)
				if e != nil {
					return out, fail("geometry_error", "could not evaluate predicate")
				}
				if !yes {
					continue
				}
			}
			out.Total++
			if out.Total <= q.Offset || len(out.Matches) >= limit {
				continue
			}
			x := l.record(a.index, append([]string{}, q.LeftColumns...))
			y := r.record(b.index, append([]string{}, q.RightColumns...))
			m := LayerMatch{x.ID, y.ID, x.Values, y.Values, distance}
			raw, e := json.Marshal(m)
			if e != nil {
				return out, invalid("invalid attributes")
			}
			budget -= len(raw) + 1
			if budget < 0 {
				return out, fail("budget_exceeded", "reduce join columns or limit")
			}
			out.Matches = append(out.Matches, m)
		}
	}
	if q.Offset > out.Total {
		return out, invalid("invalid page")
	}
	if next := q.Offset + len(out.Matches); next < out.Total {
		out.Next = &next
	}
	out.Digest = seal(out)
	return out, nil
}
