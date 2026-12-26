package cadastre

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"math"
	"path/filepath"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/peterstace/simplefeatures/geom"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func Online() []module.Tool {
	return []module.Tool{contracts.Contextual("capture_cadastre", "Preview or verify one municipal Catastro INSPIRE Buildings ZIP. Reuses one saved capture unless refresh is requested. May download up to 64 MiB from the publisher. Use dry_run first. Building dates describe the present register only.", Capture)}
}
func Offline() []module.Tool {
	return []module.Tool{contracts.Contextual("read_cadastre", "Read polygon patches from a verified municipal capture. Use the capture's projected CRS for bbox. Rings contain exterior then holes. Floors are counts only. Dates are recorded construction values, not historical coverage.", Read, func(_ string, s *jsonschema.Schema) {
		p := s.Properties
		p["kind"].Enum = []any{"Building", "BuildingPart"}
		p["crs"].Enum = []any{"EPSG:25829", "EPSG:25830", "EPSG:25831", "EPSG:4083"}
		p["spatial_filter"].Enum = []any{"intersects", "first_vertex"}
		n := 4
		p["bbox"].Type, p["bbox"].Types = "array", nil
		p["bbox"].MinItems, p["bbox"].MaxItems = &n, &n
		zero := 0.
		p["offset"].Minimum = &zero
	})}
}

type Request struct {
	ID       string    `json:"capture_id"`
	Kind     string    `json:"kind,omitempty" jsonschema:"Building or BuildingPart. Default both, in source order."`
	CRS      string    `json:"crs,omitempty" jsonschema:"Native EPSG code returned by capture_cadastre, required with bbox."`
	BBox     []float64 `json:"bbox,omitempty" jsonschema:"Projected min east, min north, max east, max north in metres."`
	Filter   string    `json:"spatial_filter,omitempty" jsonschema:"intersects (default, includes touching) or first_vertex (inclusive, does not measure overlap)."`
	Positive bool      `json:"positive_floors,omitempty" jsonschema:"Require a recorded number of above-ground floors greater than zero."`
	Offset   int       `json:"offset,omitempty"`
	Limit    int       `json:"limit,omitempty"`
}
type Result struct {
	Capture  Receipt `json:"capture"`
	Total    int     `json:"total" jsonschema:"Matching polygon patches, not the number of buildings."`
	Features int     `json:"matching_features"`
	Holes    int     `json:"matching_interior_rings"`
	Rows     []Patch `json:"rows"`
	Next     *int    `json:"next_offset,omitempty"`
}

func (q Request) validate() error {
	if q.Limit < 1 || q.Limit > 20 || q.Offset < 0 || q.Kind != "" && q.Kind != "BuildingPart" && q.Kind != "Building" {
		return invalid("invalid record kind, offset or limit")
	}
	if q.Filter != "" && q.Filter != "intersects" && q.Filter != "first_vertex" {
		return invalid("unknown spatial_filter")
	}
	if q.BBox == nil {
		if q.Filter != "" {
			return invalid("spatial_filter requires bbox")
		}
		return nil
	}
	b := q.BBox
	if q.CRS == "" || len(b) != 4 || b[0] >= b[2] || b[1] >= b[3] {
		return invalid("bbox needs native CRS and ordered xmin, ymin, xmax, ymax")
	}
	for _, v := range b {
		if math.IsNaN(v) || math.Abs(v) > 1e7 {
			return invalid("expected finite projected bounds")
		}
	}
	return nil
}

func matches(box geom.Geometry, b []float64, first bool, p Patch) bool {
	if len(b) == 0 {
		return true
	}
	xy := p.Rings[0][0]
	if first {
		return xy[0] >= b[0] && xy[0] <= b[2] && xy[1] >= b[1] && xy[1] <= b[3]
	}
	// Rejection by envelope is safe. Acceptance also checks the actual
	// polygon, so a rectangle entirely inside a courtyard is excluded.
	minX, minY, maxX, maxY := xy[0], xy[1], xy[0], xy[1]
	for _, v := range p.Rings[0] {
		minX, minY = min(minX, v[0]), min(minY, v[1])
		maxX, maxY = max(maxX, v[0]), max(maxY, v[1])
	}
	if minX > b[2] || minY > b[3] || maxX < b[0] || maxY < b[1] {
		return false
	}
	rings := make([][]float64, len(p.Rings))
	for i, r := range p.Rings {
		pts := make([]float64, 0, 2*len(r))
		for _, v := range r {
			pts = append(pts, v[0], v[1])
		}
		rings[i] = pts
	}
	return geom.Intersects(box, geom.NewPolygonXY(rings...).AsGeometry())
}

func Read(ctx context.Context, root string, q Request) (Result, error) {
	if q.Limit == 0 {
		q.Limit = 5
	}
	if err := q.validate(); err != nil {
		return Result{}, err
	}
	r, err := manifest(filepath.Join(root, "cadastre"), q.ID)
	if err != nil {
		return Result{}, err
	}
	if q.CRS != "" && q.CRS != r.CRS {
		return Result{}, invalid("coordinates must use the native capture CRS")
	}
	out := Result{Rows: []Patch{}}
	var box geom.Geometry
	if b := q.BBox; len(b) > 0 {
		box = geom.NewEnvelope(geom.XY{X: b[0], Y: b[1]}, geom.XY{X: b[2], Y: b[3]}).AsGeometry()
	}
	var last string
	receipt, err := verified(ctx, root, q.ID, func(reader io.Reader) error {
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 64<<10), maxPatch+1)
		for scanner.Scan() {
			if err := ctx.Err(); err != nil {
				return err
			}
			var p Patch
			if json.Unmarshal(scanner.Bytes(), &p) != nil || len(p.Rings) == 0 || len(p.Rings[0]) < 4 {
				return mismatch
			}
			for _, ring := range p.Rings {
				if len(ring) < 4 || ring[0] != ring[len(ring)-1] {
					return mismatch
				}
			}
			if q.Kind != "" && q.Kind != p.Kind || q.Positive && (p.Floors == nil || *p.Floors < 1) {
				continue
			}
			if !matches(box, q.BBox, q.Filter == "first_vertex", p) {
				continue
			}
			if p.ID != last {
				out.Features++
				last = p.ID
			}
			out.Holes += len(p.Rings) - 1
			if out.Total >= q.Offset && len(out.Rows) < q.Limit {
				out.Rows = append(out.Rows, p)
			}
			out.Total++
		}
		return scanner.Err()
	})
	if err != nil {
		return Result{}, err
	}
	out.Capture = receipt
	if offset := q.Offset + len(out.Rows); offset < out.Total {
		out.Next = &offset
	}
	if encoded, err := json.Marshal(out); err != nil || len(encoded) > 512<<10 {
		return Result{}, fail("budget_exceeded", "reduce limit or narrow the area")
	}
	return out, nil
}
