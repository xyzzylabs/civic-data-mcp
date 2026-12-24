package portaljoin

import (
	"context"
	"strings"
	"unicode"

	"github.com/peterstace/simplefeatures/rtree"
)

const districtDatasetID = "808daafa-d9ce-48c0-925a-fa5afdb1ed41"

// Districts indexes the ten Barcelona districts in one verified Open Data
// BCN edition. The edition does not establish historical boundaries.
type Districts struct {
	index Territories
}

// LoadDistricts requires the original Barcelona district JSON schema. The
// named WGS84 field establishes the CRS for the publisher's untagged WKT.
func LoadDistricts(ctx context.Context, root, id string) (*Districts, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := readTable(ctx, root, id)
	if err != nil {
		return nil, err
	}
	if data.scope.DatasetID != districtDatasetID || data.scope.Mode != "json" || len(data.rows) != 10 {
		return nil, invalid("expected one complete Barcelona district JSON table with ten rows")
	}
	c := Candidate{Kind: "wkt_polygon", Fields: []string{"geometria_wgs84"}, CRS: spaceGeographic}
	index := Territories{
		ids:        []string{id},
		names:      make(map[string]string, len(data.rows)),
		boundaries: make([]territoryBoundary, len(data.rows)),
	}
	items := make([]rtree.BulkItem, len(data.rows))
	for i, r := range data.rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		code, _ := r["Codi_Districte"].(string)
		n, ok := timeDigits(code, 2, 2)
		if !ok || n < 1 || n > 10 || index.names[code] != "" {
			return nil, invalid("Codi_Districte must contain each district code 01 through 10 exactly once")
		}
		name, _ := r["nom_districte"].(string)
		if len(name) > 512 || strings.TrimSpace(name) == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, invalid("invalid district name in nom_districte")
		}
		a, reason := parseArea(r, c)
		if reason != "" {
			return nil, invalid("missing or invalid Barcelona district polygon in geometria_wgs84")
		}
		index.names[code] = strings.TrimSpace(name)
		index.boundaries[i] = territoryBoundary{code, a}
		items[i] = rtree.BulkItem{Box: a.box, RecordID: i}
	}
	index.tree = rtree.BulkLoad(items)
	return &Districts{index: index}, nil
}

// Name returns the published name for an exact two-digit district code.
func (d *Districts) Name(code string) (string, bool) { return d.index.Name(code) }

// Apply only to rows already located in Barcelona (080193). Reuse the
// municipal predicate so boundaries, holes and crossings behave identically.
func (d *Districts) locate(ctx context.Context, k *keyed) (string, string, error) {
	code, reason, err := d.index.locate(ctx, k)
	switch reason {
	case "multiple_territories":
		reason = "multiple_districts"
	case "outside_territories":
		reason = "outside_districts"
	}
	return code, reason, err
}
