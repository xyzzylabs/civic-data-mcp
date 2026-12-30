package fileprobe

import (
	"bytes"
	"compress/lzw"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"testing"
)

type gpReaderFunc func([]byte, int64) (int, error)

func (r gpReaderFunc) ReadAt(p []byte, off int64) (int, error) { return r(p, off) }

func TestGeoPackageReader(t *testing.T) {
	for _, kind := range []string{"features", "attributes"} {
		b := gpTestFile(kind)
		l, n, r := GeoPackageReader(bytes.NewReader(b), int64(len(b)))
		a, c, s := GeoPackage(b)
		if l != "rows" || n != 1 || a != l || c != n || s != r {
			t.Errorf("%s: %s %d %s", kind, l, n, r)
		}
	}
}

func TestGeoPackageReaderSparse(t *testing.T) {
	// Map one leaf to an offset beyond 4 GiB without allocating a large file.
	const last uint32 = 1<<24 + 1
	const size = int64(last) * 512
	b := gpTestFile("features")
	gpBE.PutUint32(b[28:], last)
	leaf := bytes.Clone(b[4*512:])
	page := b[4*512:]
	clear(page)
	page[0] = 5
	gpBE.PutUint16(page[3:], 1)
	gpBE.PutUint16(page[5:], 507)
	gpBE.PutUint32(page[8:], 6)
	gpBE.PutUint16(page[12:], 507)
	gpBE.PutUint32(page[507:], last)
	page[511] = 1
	reads := map[int64]bool{}
	src := gpReaderFunc(func(p []byte, off int64) (int, error) {
		if reads[off] || len(p) != 512 || off < 0 || off%512 != 0 || off >= size {
			t.Fatal("unexpected page read")
		}
		reads[off] = true
		if off == size-512 {
			return copy(p, leaf), io.EOF
		}
		return bytes.NewReader(b).ReadAt(p, off)
	})
	if l, n, r := GeoPackageReader(src, size); l != "rows" || n != 1 || r != "geopackage_feature" || len(reads) != 5 {
		t.Fatalf("got %s %d %s, %d reads", l, n, r, len(reads))
	}
}

func TestGeoPackageReaderBounds(t *testing.T) {
	b := gpTestFile("features")
	size := int64(len(b))
	for _, tc := range []struct {
		name string
		src  io.ReaderAt
		size int64
		want string
	}{
		{"nil", nil, size, "review"},
		{"header", bytes.NewReader(b[:50]), size, "review"},
		{"too small", bytes.NewReader(b), size - 512, "review"},
		{"too large", bytes.NewReader(b), size + 512, "review"},
		{"unaligned", bytes.NewReader(b), size + 1, "review"},
		{"missing page", bytes.NewReader(b[:len(b)-512]), size, "structure"},
		{"short read", bytes.NewReader(b[:len(b)-1]), size, "structure"},
	} {
		if l, n, _ := GeoPackageReader(tc.src, tc.size); l != tc.want || n != 0 {
			t.Errorf("%s: %s %d", tc.name, l, n)
		}
	}
	// The contents root cannot be reused as a data leaf.
	clear(b[4*512:])
	b[4*512] = 5
	gpBE.PutUint16(b[4*512+5:], 512)
	gpBE.PutUint32(b[4*512+8:], 2)
	if l, n, _ := GeoPackageReader(bytes.NewReader(b), size); l != "review" || n != 0 {
		t.Fatal("accepted a root alias")
	}
	gpBE.PutUint32(b[4*512+8:], 5)
	if l, n, _ := GeoPackageReader(bytes.NewReader(b), size); l != "review" || n != 0 {
		t.Fatal("accepted a cycle")
	}
}

func TestGeoPackageReaderOverflowBudget(t *testing.T) {
	b := gpTestFile("attributes")
	const pages = 40000
	gpBE.PutUint32(b[28:], pages)
	// A 16 MiB payload needs more pages than the total budget allows.
	local := 39 + (gpReadBudget-39)%508
	if local > 477 {
		local = 39
	}
	start := 512 - 5 - local - 4
	p := b[4*512:]
	clear(p)
	p[0] = 13
	gpBE.PutUint16(p[3:], 1)
	gpBE.PutUint16(p[5:], uint16(start))
	gpBE.PutUint16(p[8:], uint16(start))
	copy(p[start:], []byte{0x88, 0x80, 0x80, 0, 1})
	gpBE.PutUint32(p[508:], 6)
	total := 0
	src := gpReaderFunc(func(dst []byte, off int64) (int, error) {
		total += len(dst)
		if total > gpReadBudget {
			t.Fatal("exceeded read limit")
		}
		if off < int64(len(b)) {
			return bytes.NewReader(b).ReadAt(dst, off)
		}
		gpBE.PutUint32(dst, uint32(off/512+2))
		return len(dst), nil
	})
	if l, n, r := GeoPackageReader(src, pages*512); l != "structure" || n != 0 || r != "geopackage_page_unavailable" || total != gpReadBudget {
		t.Fatalf("%s %d %s after %d bytes", l, n, r, total)
	}
}

func gpTileFixture(t *testing.T) []byte {
	t.Helper()
	data := append(gpTestFile("tiles"), make([]byte, 512)...)
	gpBE.PutUint32(data[28:], 6)
	var schema [][]byte
	for i, name := range []string{"gpkg_contents", "gpkg_spatial_ref_sys", "gpkg_tile_matrix_set", "gpkg_tile_matrix", "sites"} {
		schema = append(schema, gpTestRecord("table", name, name, i+2, "CREATE TABLE t(id)"))
	}
	gpTestLeaf(data, 1, schema...)
	gpTestLeaf(data, 4, gpTestRecord("sites", 1, 0, 0, 1, 1))
	gpTestLeaf(data, 5, gpTestRecord("sites", 0, 1, 1, 2, 2, 1, 1))
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	tag := 12 + 2*img.Len()
	if tag < 128 {
		t.Fatal("expected a two-byte BLOB type")
	}
	row := append([]byte{7, 0, 8, 8, 8, 0x80 | byte(tag>>7), byte(tag & 127)}, img.Bytes()...)
	gpTestLeaf(data, 6, row)
	return data
}

func TestGeoPackageReaderTiles(t *testing.T) {
	b := gpTileFixture(t)
	if level, n, _ := GeoPackage(b); level != "structure" || n != 0 {
		t.Fatal("changed the prefix-only contract")
	}
	if l, n, r := GeoPackageReader(bytes.NewReader(b), int64(len(b))); l != "rows" || n != 1 || r != "geopackage_tile" {
		t.Fatalf("got %s %d %s", l, n, r)
	}
	for name, mutate := range map[string]func([]byte){
		"wrong dimensions":   func(b []byte) { gpTestLeaf(b, 5, gpTestRecord("sites", 0, 1, 1, 3, 2, 1, 1)) },
		"wrong zoom":         func(b []byte) { gpTestLeaf(b, 5, gpTestRecord("sites", 1, 1, 1, 2, 2, 1, 1)) },
		"wrong SRS":          func(b []byte) { gpTestLeaf(b, 4, gpTestRecord("sites", 2, 0, 0, 1, 1)) },
		"bad image":          func(b []byte) { b[len(b)-1] ^= 1 },
		"damaged image data": func(b []byte) { b[len(b)-17] ^= 1 },
		"invalid raster":     func(b []byte) { gpTestLeaf(b, 6, gpTestRecord(nil, 0, 0, 0, []byte("HTML"))) },
	} {
		copy := bytes.Clone(b)
		mutate(copy)
		if l, n, _ := GeoPackageReader(bytes.NewReader(copy), int64(len(copy))); l != "structure" || n != 0 {
			t.Errorf("%s: got %s %d", name, l, n)
		}
	}
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewGray(image.Rect(0, 0, 4, 3)), nil); err != nil {
		t.Fatal(err)
	}
	if !gpTileImage(jpegData.Bytes(), 4, 3) || gpTileImage(jpegData.Bytes()[:jpegData.Len()-1], 4, 3) {
		t.Fatal("invalid JPEG check")
	}
}

// If a child is unavailable, the reader stops immediately. Later pages
// cannot turn a failed retrieval into an affirmative observation.
func TestGeoPackageReaderUnavailableChild(t *testing.T) {
	b := append(gpTestFile("features"), make([]byte, 1024)...)
	gpBE.PutUint32(b[28:], 7)
	copy(b[6*512:], b[4*512:5*512])
	page := b[4*512 : 5*512]
	clear(page)
	page[0] = 5
	gpBE.PutUint16(page[3:], 1)
	gpBE.PutUint16(page[5:], 507)
	gpBE.PutUint32(page[8:], 7)
	gpBE.PutUint16(page[12:], 507)
	gpBE.PutUint32(page[507:], 6)
	page[511] = 1
	src := gpReaderFunc(func(p []byte, off int64) (int, error) {
		if off == 5*512 {
			return 0, io.ErrUnexpectedEOF
		}
		if off >= 6*512 {
			t.Fatal("unexpected read after failure")
		}
		return bytes.NewReader(b).ReadAt(p, off)
	})
	if l, n, r := GeoPackageReader(src, int64(len(b))); l != "structure" || n != 0 || r != "geopackage_page_unavailable" {
		t.Fatalf("got %s %d %s", l, n, r)
	}
}

func TestGeoPackageReaderFirstPageTail(t *testing.T) {
	b := gpTestFile("features")[:512]
	gpBE.PutUint16(b[16:], 4096)
	if l, n, r := GeoPackageReader(bytes.NewReader(b), 5*4096); l != "structure" || n != 0 || r != "geopackage_page_unavailable" {
		t.Fatalf("got %s %d %s", l, n, r)
	}
}

func gpTestFloatTIFF(t *testing.T) []byte {
	t.Helper()
	var strip bytes.Buffer
	// A strip this small uses only nine-bit codes under either LZW convention.
	w := lzw.NewWriter(&strip, lzw.MSB, 8)
	if _, err := w.Write(make([]byte, 16)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	const offset = 8 + 2 + 10*12 + 4
	b := make([]byte, offset)
	order := binary.LittleEndian
	copy(b, "II*\x00")
	order.PutUint32(b[4:], 8)
	order.PutUint16(b[8:], 10)
	for i, field := range [][2]uint16{
		{256, 2}, {257, 2}, {258, 32}, {259, 5}, {262, 1},
		{273, offset}, {277, 1}, {278, 2}, {279, uint16(strip.Len())}, {339, 3},
	} {
		entry := b[10+i*12:]
		order.PutUint16(entry, field[0])
		order.PutUint16(entry[2:], 3)
		order.PutUint32(entry[4:], 1)
		order.PutUint16(entry[8:], field[1])
	}
	return append(b, strip.Bytes()...)
}

func TestGeoPackageReaderGrid(t *testing.T) {
	b := append(gpTileFixture(t), make([]byte, 4*512)...)
	gpBE.PutUint32(b[28:], 10)
	// Split the larger schema over two leaves.
	schema := [][]byte{}
	for i, name := range []string{"gpkg_contents", "gpkg_spatial_ref_sys", "gpkg_tile_matrix_set", "gpkg_tile_matrix", "sites", "gpkg_extensions", "gpkg_2d_gridded_coverage_ancillary"} {
		schema = append(schema, gpTestRecord("table", name, name, i+2, "CREATE TABLE t(id)"))
	}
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
	gpTestLeaf(b, 2, gpTestRecord("sites", "2d-gridded-coverage", "sites", "test", "", nil, nil, nil, nil, 1))
	gpTestLeaf(b, 7, gpTestRecord("sites", "tile_data", "gpkg_2d_gridded_coverage", "spec", "read-write"))
	gpTestLeaf(b, 8, gpTestRecord(nil, "sites", "float", 1, 0, 1, nil, "grid-value-is-area"))
	tile := gpTestFloatTIFF(t)
	tag := 12 + 2*len(tile)
	row := append([]byte{7, 0, 8, 8, 8, 0x80 | byte(tag>>7), byte(tag & 127)}, tile...)
	page := b[5*512 : 6*512]
	clear(page)
	start := 512 - len(row) - 3
	page[0] = 13
	gpBE.PutUint16(page[3:], 1)
	gpBE.PutUint16(page[5:], uint16(start))
	gpBE.PutUint16(page[8:], uint16(start))
	copy(page[start:], []byte{0x80 | byte(len(row)>>7), byte(len(row) & 127), 1})
	copy(page[start+3:], row)
	if l, n, r := GeoPackageReader(bytes.NewReader(b), int64(len(b))); l != "rows" || n != 1 || r != "geopackage_tile" {
		t.Fatalf("got %s %d %s", l, n, r)
	}
	for name, mutate := range map[string]func([]byte){
		"missing extension":    func(b []byte) { gpTestLeaf(b, 7) },
		"wrong coverage type":  func(b []byte) { gpTestLeaf(b, 8, gpTestRecord(nil, "sites", "integer")) },
		"unrelated metadata":   func(b []byte) { gpTestLeaf(b, 8, gpTestRecord(nil, "other", "float")) },
		"wrong dimensions":     func(b []byte) { gpTestLeaf(b, 5, gpTestRecord("sites", 0, 1, 1, 4, 2, 1, 1)) },
		"damaged LZW end":      func(b []byte) { b[6*512-1] ^= 1 },
		"invalid strip offset": func(b []byte) { b[6*512-len(tile)+10+5*12+8] = 1 },
		"wrong sample format":  func(b []byte) { b[6*512-len(tile)+10+9*12+8] = 1 },
	} {
		c := bytes.Clone(b)
		mutate(c)
		if l, n, _ := GeoPackageReader(bytes.NewReader(c), int64(len(c))); l != "structure" || n != 0 {
			t.Errorf("%s: got %s %d", name, l, n)
		}
	}
	for i := range tile {
		if gpFloatTIFF(tile[:i], 2, 2) {
			t.Fatalf("accepted partial TIFF at %d", i)
		}
	}
}
