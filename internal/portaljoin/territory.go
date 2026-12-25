package portaljoin

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/peterstace/simplefeatures/geom"
	"github.com/peterstace/simplefeatures/rtree"
)

// Territories indexes a verified set of Catalan municipal boundaries. It can
// be shared by concurrent readers. Each lazily prepared area has its own lock.
type Territories struct {
	ids        []string
	names      map[string]string
	byINE      map[string]string
	boundaries []territoryBoundary
	tree       *rtree.RTree
}

type territoryBoundary struct {
	code    string
	polygon *area
}

// LoadTerritories reads one local table or compatible partitions of the
// codimuni, nommuni, the_geom dataset. Reject the entire index on an invalid
// row, since dropping one boundary can change an ambiguous result into a hit.
func LoadTerritories(ctx context.Context, root string, ids []string) (*Territories, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 || len(ids) > 16 {
		return nil, invalid("territory_table_ids requires 1 to 16 local table IDs")
	}
	var data table
	var err error
	if len(ids) == 1 {
		data, err = readTable(ctx, root, ids[0])
	} else {
		budget := byteLimit
		data, err = loadInput(ctx, root, "", ids, nil, &budget)
	}
	if err != nil {
		return nil, err
	}
	if len(data.rows) > 2048 {
		return nil, fail("budget_exceeded", "more than 2048 municipal boundaries")
	}
	field := slices.IndexFunc(data.fields, func(f Field) bool { return f.Name == "the_geom" })
	if field < 0 {
		return nil, invalid("municipal boundaries require the_geom")
	}
	geometry, ok := areaCandidate(data.rows, data.fields[field])
	if !ok || geometry.ExplicitOnly {
		return nil, invalid("the_geom requires polygons with a known CRS")
	}
	t := &Territories{
		ids:        slices.Clone(ids),
		names:      make(map[string]string, len(data.rows)),
		byINE:      make(map[string]string, len(data.rows)),
		boundaries: make([]territoryBoundary, len(data.rows)),
	}
	items := make([]rtree.BulkItem, len(data.rows))
	municipality := Candidate{Kind: "ine6", Fields: []string{"codimuni"}}
	vertices := 0
	for i, r := range data.rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		code, reason := parseMunicipality(r, municipality)
		raw, _ := r["codimuni"].(string)
		if reason != "" || code != raw {
			return nil, invalid("codimuni must be a six-digit Catalan municipality code string")
		}
		// Five-digit INE codes omit the final check digit. Two spellings
		// of the same INE code must never select different boundaries.
		if t.byINE[code[:5]] != "" {
			return nil, invalid("duplicate municipality in boundary tables")
		}
		t.byINE[code[:5]] = code
		name, _ := r["nommuni"].(string)
		if len(name) > 512 || strings.TrimSpace(name) == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, invalid("nommuni must be a non-empty name of at most 512 bytes without control characters")
		}
		a, reason := parseArea(r, geometry)
		if reason != "" {
			return nil, invalid("missing or invalid municipal boundary polygon")
		}
		vertices += a.vertices
		if vertices > 2_000_000 {
			return nil, fail("budget_exceeded", "more than two million municipal boundary vertices")
		}
		t.names[code] = strings.TrimSpace(name)
		t.boundaries[i] = territoryBoundary{code, a}
		items[i] = rtree.BulkItem{Box: a.box, RecordID: i}
	}
	t.tree = rtree.BulkLoad(items)
	return t, nil
}

// IDs returns the verified table IDs in input order.
func (t *Territories) IDs() []string { return slices.Clone(t.ids) }

// Name looks up the publisher's name for an exact six-digit code.
func (t *Territories) Name(code string) (string, bool) {
	name, ok := t.names[code]
	return name, ok
}

// Without a fixed municipality filter, use the boundary index to derive
// the same six-digit key on both sides before the ordinary equality join.
func (q *Request) assignMunicipality() bool {
	return q.SameMunicipality && len(q.TerritoryTableIDs) != 0 && q.TerritoryCode == ""
}

// Decide once per input. Invalid or missing codes must never cause a row
// to silently switch to a different source of geography.
func (s *Side) selectMunicipalitySource(t table, in Input) error {
	if t.scope.Portal == "idescat" && !strings.HasSuffix(t.scope.DatasetID, "/mun") {
		return fail("unusable_join_key", "only municipal Idescat tables can be assigned to municipalities")
	}
	var err error
	if in.MunicipalityField != "" {
		s.Municipality, err = pick(t, municipalityAxis(t), []string{in.MunicipalityField}, "", "municipality")
		return err
	}
	if len(in.SpaceFields) == 0 {
		axis := municipalityAxis(t)
		if axis.Status != "unavailable" && axis.Status != "explicit_required" {
			s.Municipality, err = pick(t, axis, nil, "", "municipality")
			return err
		}
	}
	s.Space, err = pick(t, spatialAxis(t), in.SpaceFields, in.CRS, "space")
	return err
}

// resolveMunicipality accepts a published municipality code or a geometry
// with one containing polygon. Never drop a supplied sixth digit. The index
// is a fixed boundary edition, so historical codes may be absent.
func (t *Territories) resolveMunicipality(ctx context.Context, k *keyed) (string, string, error) {
	if k.code == "" {
		return t.locate(ctx, k)
	}
	code, ok := t.CanonicalMunicipality(k.code)
	if !ok {
		return "", "municipality_not_in_index", nil
	}
	return code, "", nil
}

// CanonicalMunicipality resolves an exact five-digit INE key or six-digit
// municipal code in this boundary edition. A supplied sixth digit must match.
func (t *Territories) CanonicalMunicipality(code string) (string, bool) {
	if len(code) == 5 {
		code = t.byINE[code]
	}
	if _, ok := t.Name(code); !ok {
		return "", false
	}
	return code, true
}

// locate uses the same OGC contains predicate as a spatial join. A boundary
// point is excluded. A polygon must be contained in full, even when its parts
// or holes would make a representative point misleading.
func (t *Territories) locate(ctx context.Context, k *keyed) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if k == nil || k.area == nil && !(k.point.Lat >= 40 && k.point.Lat <= 43.5 && k.point.Lon > 0 && k.point.Lon <= 4) {
		return "", "", invalid("territory lookup requires a valid point or polygon")
	}
	var code string
	var multiple bool
	box := k.bounds(0)
	err := t.tree.RangeSearch(box, func(i int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		b := t.boundaries[i]
		// Avoid converting a large query polygon for every small boundary
		// it spans. Box containment is necessary but never sufficient.
		outer := b.polygon.box
		if outer.MinX > box.MinX || outer.MinY > box.MinY || outer.MaxX < box.MaxX || outer.MaxY < box.MaxY {
			return nil
		}
		// Every validated polygon contains itself. This common case in a
		// boundary table join would otherwise overlay all coincident edges.
		if k.area == nil || box != outer || !geom.ExactEquals(b.polygon.shape, k.area.shape) {
			inside, err := relateAreas(b.polygon, Point{}, k.area, k.point, "contains")
			if err != nil || !inside {
				return err
			}
		}
		if code != "" {
			multiple = true
			return rtree.Stop
		}
		code = b.code
		return nil
	})
	switch {
	case err != nil:
		return "", "", err
	case multiple:
		return "", "multiple_territories", nil
	case code != "":
		return code, "", nil
	}
	// Only unmatched rows need the more expensive contact classification.
	reason := "outside_territories"
	err = t.tree.RangeSearch(box, func(i int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		intersects, err := relateAreas(t.boundaries[i].polygon, Point{}, k.area, k.point, "intersects")
		if err != nil || !intersects {
			return err
		}
		reason = "boundary_or_crossing"
		return rtree.Stop
	})
	if err != nil {
		return "", "", err
	}
	return "", reason, nil
}
