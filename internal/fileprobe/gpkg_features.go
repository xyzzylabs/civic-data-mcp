package fileprobe

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FeatureSet is a bounded projection of one registered layer. Columns lists
// scalar attributes in declaration order. SRID is a local GeoPackage ID.
type FeatureSet struct {
	Layer          string
	SRID           int
	GeometryColumn string
	Columns        []string
	Features       []Feature
	Stop           string
}

// Feature uses the SQLite INTEGER PRIMARY KEY. WKB excludes the GeoPackage
// header and envelope and is nil for SQL NULL and non-spatial attribute tables.
type Feature struct {
	ID     int64
	Values map[string]any
	WKB    []byte
}

var errFeatures = errors.New("invalid or unsupported GeoPackage layer")

func gpInternal(name string) bool {
	s := strings.ToLower(name)
	return s == "layer_styles" || strings.HasPrefix(s, "gpkg_") || strings.HasPrefix(s, "sqlite_") || strings.HasPrefix(s, "rtree_")
}

type gpLayer struct {
	FeatureSet
	shape string
	z, m  int64
}

func (d *gpProbe) layer(roots map[string]uint32, requested string) (gpLayer, bool) {
	var layer gpLayer
	if roots["gpkg_contents"] == 0 || roots["gpkg_spatial_ref_sys"] == 0 {
		return layer, false
	}
	ok := d.table(roots["gpkg_contents"], func(info []gpField) bool {
		if len(info) < 10 {
			return false
		}
		name, kind := info[0].text(), info[1].text()
		if roots[name] == 0 || gpInternal(name) || requested != "" && name != requested || len(name) > 256 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return false
		}
		if kind == "attributes" {
			layer.Layer = name
			return true
		}
		s, valid := info[9].integer()
		if kind != "features" || !valid || s < math.MinInt32 || s > math.MaxInt32 || roots["gpkg_geometry_columns"] == 0 {
			return false
		}
		return d.table(roots["gpkg_geometry_columns"], func(r []gpField) bool {
			if len(r) < 6 || r[0].text() != name || r[1].text() == "" {
				return false
			}
			srid, sok := r[3].integer()
			z, zok := r[4].integer()
			m, mok := r[5].integer()
			if !sok || srid != s || !zok || !mok || z < 0 || z > 2 || m < 0 || m > 2 {
				return false
			}
			layer.Layer, layer.SRID, layer.GeometryColumn = name, int(s), r[1].text()
			layer.shape, layer.z, layer.m = strings.ToUpper(r[2].text()), z, m
			return true
		})
	})
	return layer, ok && !d.broken && !d.missing
}

func (g *gpLayer) geometry(f gpField) ([]byte, bool) {
	if f.typ < 12 || f.typ%2 != 0 || !gpGeometry(f.body, int64(g.SRID)) {
		return nil, false
	}
	env := (f.body[3] >> 1) & 7
	wkb := f.body[8+[...]int{0, 32, 48, 48, 64}[env]:]
	var order binary.ByteOrder = binary.BigEndian
	if wkb[0] == 1 {
		order = binary.LittleEndian
	}
	if gpShape(wkb, 0, 0, true) != len(wkb) {
		return nil, false
	}
	t := order.Uint32(wkb[1:])
	shape := [...]string{"", "POINT", "LINESTRING", "POLYGON", "MULTIPOINT", "MULTILINESTRING", "MULTIPOLYGON", "GEOMETRYCOLLECTION"}[t%1000]
	dim := t / 1000
	if g.shape != "GEOMETRY" && shape != g.shape || g.z != 2 && g.z != int64(dim&1) || g.m != 2 && g.m != int64(dim>>1) {
		return nil, false
	}
	return wkb[:len(wkb):len(wkb)], true
}

func gpScalar(kind string, field gpField) (any, bool) {
	if field.typ == 0 {
		return nil, true
	}
	switch kind {
	case "INTEGER", "INT", "TINYINT", "SMALLINT", "MEDIUMINT", "BIGINT", "BOOLEAN":
		return field.integer()
	case "NUMERIC", "DECIMAL":
		if v, ok := field.integer(); ok {
			return v, true
		}
		return field.number()
	case "REAL", "FLOAT", "DOUBLE":
		return field.number()
	case "VARCHAR", "CHAR", "TEXT", "DATE", "DATETIME", "TIMESTAMP":
		if field.typ >= 13 && field.typ%2 == 1 && utf8.Valid(field.body) {
			return string(field.body), true
		}
	}
	return nil, false
}

// ExtractFeatures reads up to 256 rows in rowid order within the 16 MiB
// page budget. Passing an empty layer selects the first registered feature
// or attribute table. Stop is "limit", "end" or "page_unavailable". Missing
// bytes after a valid schema preserve only the complete rows read so far.
func ExtractFeatures(src io.ReaderAt, size int64, layer string, limit int) (FeatureSet, error) {
	if limit < 1 || limit > 256 || len(layer) > 256 || !utf8.ValidString(layer) || gpInternal(layer) {
		return FeatureSet{}, errFeatures
	}
	db, _ := openGPProbe(src, size)
	if db == nil {
		return FeatureSet{}, errFeatures
	}
	roots, ddl := db.schema()
	// A prefix may omit later sqlite_schema leaves unrelated to the chosen
	// table. Require its complete definition and all required registrations.
	partialSchema := db.missing
	db.missing = false
	g, ok := db.layer(roots, layer)
	if !ok {
		return FeatureSet{}, errFeatures
	}
	cols, pk := gpDefinition(ddl[g.Layer], g.Layer)
	if pk < 0 {
		return FeatureSet{}, errFeatures
	}
	g.Columns = []string{}
	g.Features = []Feature{}
	geom := -1
	var scalar []int
	for i, c := range cols {
		switch {
		case i == pk:
			continue
		case c.name == g.GeometryColumn:
			if c.kind != g.shape && c.kind != "GEOMETRY" && c.kind != "BLOB" {
				return FeatureSet{}, errFeatures
			}
			geom = i
		case gpInternal(c.name) || c.kind == "BLOB" || c.kind == "BINARY" || c.kind == "VARBINARY":
			continue
		default:
			scalar = append(scalar, i)
			g.Columns = append(g.Columns, c.name)
		}
	}
	if g.GeometryColumn != "" && geom < 0 {
		return FeatureSet{}, errFeatures
	}
	g.Stop = "end"
	db.tableWithID(roots[g.Layer], func(id int64, fields []gpField) bool {
		n := len(g.Features)
		if len(fields) != len(cols) || fields[pk].typ != 0 || n > 0 && id <= g.Features[n-1].ID {
			db.broken = true
			return true
		}
		feature := Feature{ID: id, Values: make(map[string]any, len(scalar))}
		if geom >= 0 && fields[geom].typ != 0 {
			wkb, valid := g.geometry(fields[geom])
			if !valid {
				db.broken = true
				return true
			}
			feature.WKB = wkb
		}
		for _, i := range scalar {
			v, valid := gpScalar(cols[i].kind, fields[i])
			if !valid {
				db.broken = true
				return true
			}
			feature.Values[cols[i].name] = v
		}
		g.Features = append(g.Features, feature)
		if len(g.Features) == limit {
			g.Stop = "limit"
			return true
		}
		return false
	})
	if db.broken {
		return FeatureSet{}, errFeatures
	}
	if db.missing || partialSchema && g.Stop == "end" {
		g.Stop = "page_unavailable"
	}
	return g.FeatureSet, nil
}
