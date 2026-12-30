package fileprobe

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"strings"
	"testing"
)

func rasterFixture(t *testing.T, compressed bool) []byte {
	t.Helper()
	b := append(gpTileFixture(t), make([]byte, 4*512)...)
	gpBE.PutUint32(b[28:], 10)
	var schema [][]byte
	for i, name := range []string{"gpkg_contents", "gpkg_spatial_ref_sys", "gpkg_tile_matrix_set", "gpkg_tile_matrix", "sites", "gpkg_extensions", "gpkg_2d_gridded_coverage_ancillary"} {
		schema = append(schema, gpTestRecord("table", name, name, i+2, nil))
	}
	// The tile DDL and blob need two-byte SQLite serial types.
	const ddl = "CREATE TABLE sites(id INTEGER PRIMARY KEY,zoom_level INT,tile_column INT,tile_row INT,tile_data BLOB)"
	tag := 13 + 2*len(ddl)
	entry := append([]byte{7, 23, 23, 23, 1, 0x80 | byte(tag>>7), byte(tag & 127)}, schema[4][6:]...)
	schema[4] = append(entry, ddl...)
	gpTestLeaf(b, 9, schema[:4]...)
	gpTestLeaf(b, 10, schema[4:]...)
	clear(b[100:512])
	b[100] = 5
	gpBE.PutUint16(b[103:], 1)
	gpBE.PutUint16(b[105:], 507)
	gpBE.PutUint32(b[108:], 10)
	gpBE.PutUint16(b[112:], 507)
	gpBE.PutUint32(b[507:], 9)
	b[511] = 4
	gpTestLeaf(b, 2, gpTestRecord("layer_styles", "attributes", "styles", "", "", nil, nil, nil, nil, 0), gpTestRecord("sites", "2d-gridded-coverage", "sites", "", "", 11, 21, 21, 35, 1))
	gpTestLeaf(b, 4, gpTestRecord("sites", 1, 10, 20, 22, 36))
	gpTestLeaf(b, 5, gpTestRecord("sites", 1, 3, 2, 2, 2, 2, 4))
	gpTestLeaf(b, 7, gpTestRecord("sites", "tile_data", "gpkg_2d_gridded_coverage", "spec", "read-write"))
	gpTestLeaf(b, 8, gpTestRecord(nil, "sites", "float", 1, 0, 1, -99, "grid-value-is-area"))
	tile := gpTestFloatTIFF(t)
	if !compressed {
		le := binary.LittleEndian
		le.PutUint16(tile[10+3*12+8:], 1)
		le.PutUint16(tile[10+8*12+8:], 16)
		tile = tile[:134]
		for _, v := range []float32{-99, 0, 7.25, -3.5} {
			tile = le.AppendUint32(tile, math.Float32bits(v))
		}
	}
	tag = 12 + 2*len(tile)
	row := append([]byte{7, 0, 9, 1, 9, 0x80 | byte(tag>>7), byte(tag & 127), 2}, tile...)
	page := b[5*512 : 6*512]
	clear(page)
	pos := len(page) - 3 - len(row)
	page[0] = 13
	gpBE.PutUint16(page[3:], 1)
	gpBE.PutUint16(page[5:], uint16(pos))
	gpBE.PutUint16(page[8:], uint16(pos))
	copy(page[pos:], []byte{0x80 | byte(len(row)>>7), byte(len(row) & 127), 1})
	copy(page[pos+3:], row)
	return b
}

func TestRasterExtract(t *testing.T) {
	b := rasterFixture(t, false)
	size := int64(len(b))
	set, e := ExtractRaster(bytes.NewReader(b), size, "", 256)
	if e != nil || set.Layer != "sites" || set.SRID != 1 || set.Stop != "tile_end" || len(set.Cells) != 3 {
		t.Fatal(set, e)
	}
	// The first pixel is no-data. The second is a measured zero.
	for i, want := range []struct {
		col, row int
		x, y, v  float64
	}{{1, 0, 21, 26, 0}, {0, 1, 19, 22, 7.25}, {1, 1, 21, 22, -3.5}} {
		c := set.Cells[i]
		if c.Zoom != 1 || c.TileX != 2 || c.TileY != 1 || c.Col != want.col || c.Row != want.row || c.X != want.x || c.Y != want.y || c.Value == nil || *c.Value != want.v {
			t.Fatal(c)
		}
	}
	raw, e := CapturePages(bytes.NewReader(b), size)
	if e != nil {
		t.Fatal(e)
	}
	src, n, e := OpenPages(raw)
	if e != nil {
		t.Fatal(e)
	}
	if replay, e := ExtractRaster(src, n, "sites", 256); e != nil || !reflect.DeepEqual(set, replay) {
		t.Fatal(replay, e)
	}
	if one, e := ExtractRaster(src, n, "", 1); e != nil || one.Stop != "limit" || !reflect.DeepEqual(set.Cells[:1], one.Cells) {
		t.Fatal(one, e)
	}
}

func TestRasterLZW(t *testing.T) {
	b := rasterFixture(t, true)
	for _, tc := range []struct {
		marker any
		count  int
	}{{nil, 4}, {0, 0}} {
		gpTestLeaf(b, 8, gpTestRecord(nil, "sites", "float", 1, 0, 1, tc.marker, "grid-value-is-center"))
		set, e := ExtractRaster(bytes.NewReader(b), int64(len(b)), "", 8)
		if e != nil || set.Cells == nil || len(set.Cells) != tc.count || set.Stop != "tile_end" {
			t.Fatal(e, set)
		}
	}
	// Clear, 254 literal codes, then the first 10-bit code and end marker.
	var data, want []byte
	var bits uint32
	used := 0
	code := func(v, width int) {
		bits = bits<<width | uint32(v)
		used += width
		for used >= 8 {
			used -= 8
			data = append(data, byte(bits>>used))
		}
	}
	code(256, 9)
	for i := range 254 {
		code(i, 9)
		want = append(want, byte(i))
	}
	code(258, 10)
	code(257, 10)
	if used != 0 {
		data = append(data, byte(bits<<(8-used)))
	}
	want = append(want, 0, 1)
	if !gpLZWLength(data, len(want)) || !bytes.Equal(expandRasterLZW(data, len(want)), want) {
		t.Fatal("TIFF early width change")
	}
}

func TestRasterRefusals(t *testing.T) {
	b := rasterFixture(t, false)
	for _, tc := range []struct {
		layer string
		limit int
	}{{"", 0}, {"", 257}, {"other", 1}, {"layer_styles", 1}, {strings.Repeat("x", 257), 1}} {
		if _, e := ExtractRaster(bytes.NewReader(b), int64(len(b)), tc.layer, tc.limit); e == nil {
			t.Fatal(tc)
		}
	}
	if _, e := ExtractRaster(bytes.NewReader(b[:len(b)-1]), int64(len(b)), "", 1); e == nil {
		t.Fatal("missing page")
	}
	for name, change := range map[string]func([]byte){
		"no extension":            func(b []byte) { gpTestLeaf(b, 7) },
		"no matrix":               func(b []byte) { gpTestLeaf(b, 5) },
		"no extent":               func(b []byte) { gpTestLeaf(b, 4) },
		"different SRID":          func(b []byte) { gpTestLeaf(b, 4, gpTestRecord("sites", 2, 10, 20, 22, 36)) },
		"ambiguous bounds":        func(b []byte) { r := gpTestRecord("sites", 1, 10, 20, 22, 36); gpTestLeaf(b, 4, r, r) },
		"inconsistent dimensions": func(b []byte) { gpTestLeaf(b, 5, gpTestRecord("sites", 1, 3, 2, 2, 2, 1, 4)) },
		"out of grid":             func(b []byte) { gpTestLeaf(b, 5, gpTestRecord("sites", 1, 2, 2, 2, 2, 3, 4)) },
		"unsupported grid": func(b []byte) {
			gpTestLeaf(b, 8, gpTestRecord(nil, "sites", "float", 1, 0, 1, nil, "grid-value-is-corner"))
		},
		"scaled coverage": func(b []byte) {
			gpTestLeaf(b, 8, gpTestRecord(nil, "sites", "float", 2, 0, 1, nil, "grid-value-is-area"))
		},
		"wrong column":      func(b []byte) { b[bytes.Index(b, []byte("tile_column"))] = 'X' },
		"nonfinite":         func(b []byte) { binary.LittleEndian.PutUint32(b[6*512-4:], math.Float32bits(float32(math.Inf(1)))) },
		"wrong compression": func(b []byte) { b[6*512-150+10+3*12+8] = 8 },
	} {
		t.Run(name, func(t *testing.T) {
			c := bytes.Clone(b)
			change(c)
			if set, e := ExtractRaster(bytes.NewReader(c), int64(len(c)), "", 1); e == nil || len(set.Cells) != 0 {
				t.Fatal("accepted invalid raster")
			}
		})
	}
}
