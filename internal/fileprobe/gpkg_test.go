package fileprobe

import (
	"bytes"
	"errors"
	"testing"
)

// Build only the SQLite structures used in the probe, with single-byte
// varints and 512-byte pages. No filesystem, SQL driver or network access.
func gpTestRecord(values ...any) []byte {
	header := []byte{byte(len(values) + 1)}
	var body []byte
	for _, v := range values {
		switch v := v.(type) {
		case nil:
			header = append(header, 0)
		case int:
			header = append(header, 1)
			body = append(body, byte(v))
		case string:
			header = append(header, byte(13+2*len(v)))
			body = append(body, v...)
		case []byte:
			header = append(header, byte(12+2*len(v)))
			body = append(body, v...)
		default:
			panic("unsupported test field")
		}
	}
	return append(header, body...)
}

func gpTestLeaf(data []byte, page int, records ...[]byte) {
	p := data[512*(page-1) : 512*page]
	header := p
	if page == 1 {
		header = p[100:]
	}
	header[0] = 13
	gpBE.PutUint16(header[3:], uint16(len(records)))
	low := len(p)
	for i, r := range records {
		if len(r) >= 128 {
			panic("test row needs a longer varint")
		}
		low -= 2 + len(r)
		copy(p[low:], append([]byte{byte(len(r)), byte(i + 1)}, r...))
		gpBE.PutUint16(header[8+2*i:], uint16(low))
	}
	gpBE.PutUint16(header[5:], uint16(low))
}

func gpTestFile(kind string) []byte {
	data := make([]byte, 5*512)
	copy(data, "SQLite format 3\x00")
	gpBE.PutUint16(data[16:], 512)
	copy(data[18:], []byte{1, 1, 0, 64, 32, 32})
	gpBE.PutUint32(data[28:], 5)
	gpBE.PutUint32(data[44:], 4)
	gpBE.PutUint32(data[56:], 1)
	copy(data[68:], "GPKG")
	var schema [][]byte
	for i, name := range []string{"gpkg_contents", "gpkg_spatial_ref_sys", "gpkg_geometry_columns", "sites"} {
		schema = append(schema, gpTestRecord("table", name, name, i+2, "CREATE TABLE "+name+"(id)"))
	}
	gpTestLeaf(data, 1, schema...)
	gpTestLeaf(data, 2, gpTestRecord("sites", kind, "sites", "sample", "2020-01-01", nil, nil, nil, nil, 1))
	gpTestLeaf(data, 3, gpTestRecord("sample", 1, "sample", 1, "undefined", ""))
	gpTestLeaf(data, 4, gpTestRecord("sites", "geom", "POINT", 1, 0, 0))
	point := make([]byte, 29)
	copy(point, []byte{'G', 'P', 0, 1, 1, 0, 0, 0, 1, 1})
	if kind == "attributes" {
		gpTestLeaf(data, 5, gpTestRecord(nil, "blue"))
	} else {
		gpTestLeaf(data, 5, gpTestRecord(nil, point))
	}
	return data
}

func TestGeoPackage(t *testing.T) {
	for _, tc := range []struct {
		kind, level string
		count       int
		reason      string
	}{
		{"features", "rows", 1, "geopackage_feature"},
		{"attributes", "rows", 1, "geopackage_attribute"},
		{"tiles", "structure", 0, "geopackage_no_observed_record"},
	} {
		data := gpTestFile(tc.kind)
		level, n, reason := GeoPackagePages(data, func(int64, int64) ([]byte, error) { t.Fatal("unexpected range request"); return nil, nil })
		if level != tc.level || n != tc.count || reason != tc.reason {
			t.Errorf("%s: got %s %d %s", tc.kind, level, n, reason)
		}
	}
}

func TestGeoPackagePrefix(t *testing.T) {
	data := gpTestFile("features")
	for i := 0; i < len(data); i++ {
		level, n, _ := GeoPackage(data[:i])
		if level == "rows" || n != 0 {
			t.Fatalf("false observation at prefix %d", i)
		}
	}
	for _, tc := range []struct{ name, want string }{
		{"complete", "rows"},
		{"error", "structure"},
		{"short", "structure"},
		{"long", "structure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			level, _, _ := GeoPackagePages(data[:2048], func(offset, length int64) ([]byte, error) {
				calls++
				if offset != 2048 || length != 512 {
					t.Fatal("wrong range")
				}
				switch tc.name {
				case "error":
					return nil, errors.New("unavailable")
				case "short":
					return data[2048:2559], nil
				case "long":
					return data[2047:], nil
				default:
					return data[2048:], nil
				}
			})
			if calls != 1 || level != tc.want {
				t.Errorf("got %s with %d calls", level, calls)
			}
		})
	}
}

func TestGeoPackagePageBudget(t *testing.T) {
	data := append(gpTestFile("features"), make([]byte, 7*512)...)
	gpBE.PutUint32(data[28:], 12)
	// Seven children, only the last has a feature.
	copy(data[11*512:], data[4*512:5*512])
	p := data[4*512 : 5*512]
	clear(p)
	p[0] = 5
	gpBE.PutUint16(p[3:], 6)
	gpBE.PutUint16(p[5:], 512-6*5)
	gpBE.PutUint32(p[8:], 12)
	for i := 0; i < 6; i++ {
		gpTestLeaf(data, 6+i)
		pos := 512 - 5*(i+1)
		gpBE.PutUint16(p[12+i*2:], uint16(pos))
		gpBE.PutUint32(p[pos:], uint32(6+i))
		p[pos+4] = byte(i + 1)
	}
	end := int64(5 * 512)
	level, n, _ := GeoPackagePages(data[:end], func(offset, length int64) ([]byte, error) {
		if length != 512 || offset != end || offset >= 11*512 {
			t.Fatal("overlapping or unexpected request")
		}
		end += length
		return data[offset:end], nil
	})
	if level != "structure" || n != 0 || end != 11*512 {
		t.Fatalf("got %s %d, end %d", level, n, end)
	}
	if level, n, _ := GeoPackage(data); level != "rows" || n != 1 {
		t.Fatalf("full scan: got %s %d", level, n)
	}
	gpBE.PutUint32(p[8:], 5)
	if l, _, _ := GeoPackage(data); l != "review" {
		t.Fatal("accepted tree cycle")
	}
}

func TestGeoPackageInsufficientEvidence(t *testing.T) {
	for _, mutate := range []func([]byte){
		func(b []byte) { gpTestLeaf(b, 5) },
		func(b []byte) { gpTestLeaf(b, 4) },
		func(b []byte) { gpTestLeaf(b, 5, gpTestRecord(nil, []byte("GP"))) },
		func(b []byte) { b[len(b)-29+4] = 2 },    // mismatched SRS
		func(b []byte) { b[len(b)-29+3] = 0x11 }, // empty geometry
		func(b []byte) { b[len(b)-29+9] = 0 },    // invalid WKB type
	} {
		data := gpTestFile("features")
		mutate(data)
		if level, n, r := GeoPackage(data); level != "structure" || n != 0 {
			t.Errorf("got %s %d %s", level, n, r)
		}
	}
}

func TestGeoPackageRefusals(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("<html>error</html>"), make([]byte, 128<<10+1)} {
		if l, n, _ := GeoPackage(b); l != "review" || n != 0 {
			t.Error("accepted invalid prefix")
		}
	}
	for name, mutate := range map[string]func([]byte){
		"page size":        func(b []byte) { b[17] = 1 },
		"page count":       func(b []byte) { b[31] = 4 },
		"application":      func(b []byte) { b[68] = 0 },
		"encoding":         func(b []byte) { b[59] = 2 },
		"page type":        func(b []byte) { b[100] = 0 },
		"cell pointer":     func(b []byte) { gpBE.PutUint16(b[108:], 1) },
		"malformed record": func(b []byte) { b[len(b)-32] = 0 },
		"alias":            func(b []byte) { i := bytes.Index(b, []byte("sitessites\x05")); b[i+10] = 2 },
		"outside database": func(b []byte) { i := bytes.Index(b, []byte("sitessites\x05")); b[i+10] = 6 },
	} {
		data := gpTestFile("features")
		mutate(data)
		level, n, r := GeoPackagePages(data, func(int64, int64) ([]byte, error) { t.Fatal("unexpected read"); return nil, nil })
		if level != "review" || n != 0 {
			t.Errorf("%s: got %s %d %s", name, level, n, r)
		}
	}
}

// One 1024-byte payload, 39 bytes local and two overflow pages. The
// record header uses a two-byte SQLite serial type for the text value.
func TestGeoPackageOverflow(t *testing.T) {
	data := append(gpTestFile("attributes"), make([]byte, 1024)...)
	gpBE.PutUint32(data[28:], 7)
	row := append([]byte{3, 0x90, 0x07}, bytes.Repeat([]byte{'x'}, 1021)...)
	page := data[4*512 : 5*512]
	clear(page)
	page[0] = 13
	gpBE.PutUint16(page[3:], 1)
	gpBE.PutUint16(page[5:], 466)
	gpBE.PutUint16(page[8:], 466)
	copy(page[466:], []byte{0x88, 0x00, 1})
	copy(page[469:], row[:39])
	gpBE.PutUint32(page[508:], 6)
	gpBE.PutUint32(data[5*512:], 7)
	copy(data[5*512+4:], row[39:547])
	copy(data[6*512+4:], row[547:])
	if l, n, r := GeoPackageReader(bytes.NewReader(data), int64(len(data))); l != "rows" || n != 1 || r != "geopackage_attribute" {
		t.Fatal("failed to read the complete chain")
	}
	if l, n, _ := GeoPackage(data[:6*512]); l != "structure" || n != 0 {
		t.Fatal("counted an incomplete chain")
	}
	calls := 0
	l, n, r := GeoPackagePages(data[:5*512], func(off, size int64) ([]byte, error) {
		if off != int64(5+calls)*512 || size != 512 {
			t.Fatal("unexpected page")
		}
		calls++
		return data[off : off+size], nil
	})
	if l != "rows" || n != 1 || r != "geopackage_attribute" || calls != 2 {
		t.Fatalf("got %s %d %s, %d calls", l, n, r, calls)
	}
	for _, tc := range []struct {
		name string
		off  int
		id   uint32
	}{
		{"loop", 5 * 512, 6},
		{"root alias", 5 * 512, 2},
		{"outside", 5 * 512, 8},
		{"early end", 5 * 512, 0},
		{"extra page", 6 * 512, 6},
	} {
		corrupt := bytes.Clone(data)
		gpBE.PutUint32(corrupt[tc.off:], tc.id)
		if l, n, _ := GeoPackage(corrupt); l != "review" || n != 0 {
			t.Fatalf("accepted %s", tc.name)
		}
	}
}

func TestGeoPackageGeometryLengths(t *testing.T) {
	header := []byte{'G', 'P', 0, 1, 1, 0, 0, 0}
	line := append([]byte{1, 2, 0, 0, 0, 2, 0, 0, 0}, make([]byte, 32)...)
	polygon := append([]byte{1, 3, 0, 0, 0, 1, 0, 0, 0, 4, 0, 0, 0}, make([]byte, 64)...)
	multi := append([]byte{1, 6, 0, 0, 0, 1, 0, 0, 0}, polygon...)
	for _, wkb := range [][]byte{line, polygon, multi} {
		geom := append(header, wkb...)
		if !gpGeometry(geom, 1) || gpGeometry(geom[:len(geom)-1], 1) {
			t.Fatal("incorrect geometry length check")
		}
	}
}
