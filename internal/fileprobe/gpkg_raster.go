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

// RasterSet samples a single coverage tile in storage order. Stop is "limit"
// or "tile_end". The SRID is a native package identifier, not a CRS lookup.
type RasterSet struct {
	Layer string
	SRID  int
	Cells []RasterCell
	Stop  string
}

// RasterCell identifies a zero-based tile and pixel. X and Y are its center
// in the native tile matrix. Value is the stored Float32 widened to Float64.
// Explicit data_null cells are omitted. A valid zero has a non-nil Value.
type RasterCell struct {
	Zoom, TileX, TileY, Col, Row int
	X, Y                         float64
	Value                        *float64
}

var errRaster = errors.New("invalid or unsupported raster sample")

type gridTile struct {
	z, x, y, width, height int
	left, top, dx, dy      float64
	nodata                 *float32
	data                   []byte
}

// ExtractRaster reads only the first stored tile of a supported coverage.
// It never fills missing cells from another tile or zoom. Coverage metadata
// must declare identity scaling. No per-tile calibration or unit conversion
// is applied and no style, ancillary statistics or display tile is sampled.
func ExtractRaster(src io.ReaderAt, size int64, layer string, limit int) (RasterSet, error) {
	if limit < 1 || limit > 256 || len(layer) > 256 || !utf8.ValidString(layer) {
		return RasterSet{}, errRaster
	}
	d, why := openGPProbe(src, size)
	if why != "" {
		return RasterSet{}, errRaster
	}
	roots, ddl := d.schema()
	for _, table := range []string{"gpkg_contents", "gpkg_spatial_ref_sys", "gpkg_tile_matrix_set", "gpkg_tile_matrix", "gpkg_extensions", "gpkg_2d_gridded_coverage_ancillary"} {
		if roots[table] == 0 {
			return RasterSet{}, errRaster
		}
	}
	var out RasterSet
	ok := d.table(roots["gpkg_contents"], func(info []gpField) bool {
		if len(info) < 10 || info[1].text() != "2d-gridded-coverage" {
			return false
		}
		name := info[0].text()
		if layer != "" && name != layer || name == "" || len(name) > 256 || roots[name] == 0 || gpInternal(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return false
		}
		// Swapping the two integer tile indices can produce plausible yet wrong
		// centers. Check the physical column order before using any tile.
		cols, pk := gpDefinition(ddl[name], name)
		if pk != 0 || len(cols) != 5 || cols[4].kind != "BLOB" {
			return false
		}
		for i, key := range []string{"zoom_level", "tile_column", "tile_row", "tile_data"} {
			if !strings.EqualFold(cols[i+1].name, key) {
				return false
			}
		}
		srid, ok := info[9].integer()
		if !ok || srid <= 0 || srid > math.MaxInt32 {
			return false
		}
		var g gridTile
		if !g.read(d, roots, name, srid) {
			return false
		}
		cells, ok := g.sample(limit)
		if !ok {
			return false
		}
		out = RasterSet{Layer: name, SRID: int(srid), Cells: cells, Stop: "tile_end"}
		if len(cells) == limit {
			out.Stop = "limit"
		}
		return true
	})
	if !ok || d.broken || d.missing {
		return RasterSet{}, errRaster
	}
	return out, nil
}

// Require one unambiguous metadata row for the requested layer or zoom.
// Do not use the narrower gpkg_contents extent to georeference a tile.
func rasterRow(d *gpProbe, root uint32, match func([]gpField) bool) []gpField {
	var row []gpField
	duplicate := d.table(root, func(fields []gpField) bool {
		if !match(fields) {
			return false
		}
		if row != nil {
			return true
		}
		row = fields
		return false
	})
	if duplicate || d.broken || d.missing {
		return nil
	}
	return row
}

func (g *gridTile) read(d *gpProbe, roots map[string]uint32, name string, srid int64) bool {
	if !d.table(roots["gpkg_extensions"], func(r []gpField) bool {
		return len(r) >= 5 && r[0].text() == name && r[1].text() == "tile_data" && r[2].text() == "gpkg_2d_gridded_coverage"
	}) {
		return false
	}
	meta := rasterRow(d, roots["gpkg_2d_gridded_coverage_ancillary"], func(r []gpField) bool { return len(r) >= 2 && r[1].text() == name })
	if len(meta) < 8 || meta[2].text() != "float" {
		return false
	}
	scale, a := meta[3].number()
	offset, b := meta[4].number()
	encoding := meta[7].text()
	if !a || !b || scale != 1 || offset != 0 || encoding != "grid-value-is-area" && encoding != "grid-value-is-center" {
		return false
	}
	if meta[6].typ != 0 {
		v, ok := meta[6].number()
		nodata := float32(v)
		if !ok || math.IsInf(float64(nodata), 0) || v != 0 && nodata == 0 {
			return false
		}
		g.nodata = &nodata
	}
	set := rasterRow(d, roots["gpkg_tile_matrix_set"], func(r []gpField) bool { return len(r) > 0 && r[0].text() == name })
	if len(set) < 6 {
		return false
	}
	id, ok := set[1].integer()
	if !ok || id != srid {
		return false
	}
	left, a := set[2].number()
	bottom, b := set[3].number()
	right, c := set[4].number()
	top, e := set[5].number()
	if !a || !b || !c || !e || left >= right || bottom >= top {
		return false
	}
	g.left, g.top = left, top
	var tile []gpField
	d.table(roots[name], func(r []gpField) bool { tile = r; return true })
	if len(tile) != 5 || tile[0].typ != 0 || tile[4].typ < 12 || tile[4].typ%2 != 0 {
		return false
	}
	z, a := tile[1].integer()
	x, b := tile[2].integer()
	y, c := tile[3].integer()
	if !a || !b || !c || z < 0 || z > math.MaxInt32 || x < 0 || y < 0 {
		return false
	}
	m := rasterRow(d, roots["gpkg_tile_matrix"], func(r []gpField) bool {
		if len(r) < 2 || r[0].text() != name {
			return false
		}
		level, ok := r[1].integer()
		return ok && level == z
	})
	if len(m) < 8 {
		return false
	}
	cols, a := m[2].integer()
	rows, b := m[3].integer()
	w, c := m[4].integer()
	h, e := m[5].integer()
	if !a || !b || !c || !e || x >= cols || y >= rows || cols > math.MaxInt32 || rows > math.MaxInt32 || w < 1 || h < 1 || w > 1024 || h > 1024 {
		return false
	}
	dx, a := m[6].number()
	dy, b := m[7].number()
	if !a || !b || !gridSpan(right-left, dx, cols*w) || !gridSpan(top-bottom, dy, rows*h) {
		return false
	}
	g.z, g.x, g.y = int(z), int(x), int(y)
	g.width, g.height = int(w), int(h)
	g.dx, g.dy = dx, dy
	g.data = tile[4].body
	return true
}

func gridSpan(extent, step float64, n int64) bool {
	return step > 0 && !math.IsInf(extent, 0) && math.Abs(extent-step*float64(n)) <= extent*1e-8
}

func (g *gridTile) sample(limit int) ([]RasterCell, bool) {
	data, order := rasterStrip(g.data, g.width, g.height)
	if data == nil {
		return nil, false
	}
	cells := make([]RasterCell, 0, limit)
	for i := 0; i < len(data)/4; i++ {
		v := math.Float32frombits(order.Uint32(data[4*i:]))
		if g.nodata != nil && v == *g.nodata {
			continue
		}
		value := float64(v)
		if math.IsInf(value, 0) || math.IsNaN(value) {
			return nil, false
		}
		if len(cells) == limit {
			continue
		}
		col, row := i%g.width, i/g.width
		x := g.left + (float64(g.x)*float64(g.width)+float64(col)+0.5)*g.dx
		y := g.top - (float64(g.y)*float64(g.height)+float64(row)+0.5)*g.dy
		if math.IsInf(x, 0) || math.IsInf(y, 0) {
			return nil, false
		}
		cells = append(cells, RasterCell{Zoom: g.z, TileX: g.x, TileY: g.y, Col: col, Row: row, X: x, Y: y, Value: &value})
	}
	return cells, true
}

// The common probe checks directory bounds, tags, strip extent, byte count,
// and the entire TIFF LZW code stream. Narrow that subset to untransformed,
// top-left, MSB-first samples with no additional tiles or auxiliary tags.
func rasterStrip(b []byte, w, h int) ([]byte, binary.ByteOrder) {
	if !gpFloatTIFF(b, int64(w), int64(h)) {
		return nil, nil
	}
	var order binary.ByteOrder = binary.LittleEndian
	if b[0] == 'M' {
		order = binary.BigEndian
	}
	dir := int(order.Uint32(b[4:]))
	count := int(order.Uint16(b[dir:]))
	var compression, offset, length int
	var lastTag uint16
	for i := 0; i < count; i++ {
		tag := b[dir+2+12*i:]
		if order.Uint16(tag) <= lastTag {
			return nil, nil
		}
		lastTag = order.Uint16(tag)
		value := int(order.Uint32(tag[8:]))
		if order.Uint16(tag[2:]) == 3 {
			value = int(order.Uint16(tag[8:]))
		}
		switch order.Uint16(tag) {
		case 256, 257, 258, 262, 277, 278, 284, 339:
		case 259:
			compression = value
		case 273:
			offset = value
		case 279:
			length = value
		case 266, 274, 317:
			if order.Uint16(tag[2:]) != 3 || order.Uint32(tag[4:]) != 1 || value != 1 {
				return nil, nil
			}
		default:
			return nil, nil
		}
	}
	strip := b[offset : offset+length]
	if compression == 5 {
		strip = expandRasterLZW(strip, 4*w*h)
	}
	return strip, order
}

// TIFF LZW changes code width one entry earlier than compress/lzw. Store
// dictionary entries as ranges into the already decoded strip. Each new
// entry is the previous string followed by the first byte of this one.
func expandRasterLZW(src []byte, want int) []byte {
	var dict [4096]struct{ lo, hi int }
	out := make([]byte, 0, want)
	width, next, previous := 9, 258, -1
	var bits uint32
	available := 0
	for {
		for available < width {
			if len(src) == 0 {
				return nil
			}
			bits = bits<<8 | uint32(src[0])
			src = src[1:]
			available += 8
		}
		available -= width
		code := int(bits>>available) & ((1 << width) - 1)
		start := len(out)
		switch {
		case code == 256:
			width, next, previous = 9, 258, -1
			continue
		case code == 257:
			if start != want {
				return nil
			}
			return out
		case code < 256:
			out = append(out, byte(code))
		case code < next:
			entry := dict[code]
			out = append(out, out[entry.lo:entry.hi]...)
		case code == next && previous >= 0:
			out = append(out, out[previous:]...)
			out = append(out, out[previous])
		default:
			return nil
		}
		if len(out) > want {
			return nil
		}
		if previous >= 0 && next < len(dict) {
			dict[next].lo, dict[next].hi = previous, start+1
			next++
			if width < 12 && next+1 == 1<<width {
				width++
			}
		}
		previous = start
	}
}
