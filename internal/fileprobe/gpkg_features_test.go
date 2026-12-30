package fileprobe

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"reflect"
	"testing"
)

// Use the compact synthetic SQLite fixtures, with a two-byte TEXT serial
// type for longer CREATE TABLE statements.
func gpProjectionFixture(t *testing.T, kind, sql string) []byte {
	t.Helper()
	data := gpTestFile(kind)
	var schema [][]byte
	for i, name := range []string{"gpkg_contents", "gpkg_spatial_ref_sys", "gpkg_geometry_columns"} {
		schema = append(schema, gpTestRecord("table", name, name, i+2, "CREATE TABLE t(id)"))
	}
	row := gpTestRecord("table", "sites", "sites", 5, nil)
	tag := 13 + 2*len(sql)
	if tag < 128 {
		t.Fatal("expected long SQL text")
	}
	entry := append([]byte{7}, row[1:5]...)
	entry = append(entry, byte(128|tag>>7), byte(tag&127))
	entry = append(entry, row[6:]...)
	schema = append(schema, append(entry, sql...))
	gpTestLeaf(data, 1, schema...)
	return data
}

func gpPoint() []byte {
	pt := make([]byte, 29)
	copy(pt, []byte{'G', 'P', 0, 1, 1, 0, 0, 0, 1, 1})
	binary.LittleEndian.PutUint64(pt[13:], math.Float64bits(2.5))
	binary.LittleEndian.PutUint64(pt[21:], math.Float64bits(-1))
	return pt
}

const gpPointSQL = "CREATE TABLE sites(fid INTEGER PRIMARY KEY,geom POINT,\"x y\" REAL,p TEXT,h BLOB,gpkg_note TEXT)"

func TestExtractFeatures(t *testing.T) {
	b := gpProjectionFixture(t, "features", gpPointSQL)
	pt := gpPoint()
	gpTestLeaf(b, 5, gpTestRecord(nil, pt, 7, "É", []byte{123}, "hidden"), gpTestRecord(nil, pt, nil, "", nil, nil))
	page := b[4*512:]
	page[int(gpBE.Uint16(page[8:]))+1] = 7
	page[int(gpBE.Uint16(page[10:]))+1] = 31
	result, err := ExtractFeatures(bytes.NewReader(b), int64(len(b)), "", 256)
	want := FeatureSet{
		Layer: "sites", SRID: 1, GeometryColumn: "geom", Columns: []string{"x y", "p"}, Stop: "end",
		Features: []Feature{
			{ID: 7, Values: map[string]any{"x y": float64(7), "p": "É"}, WKB: pt[8:]},
			{ID: 31, Values: map[string]any{"x y": nil, "p": ""}, WKB: pt[8:]},
		},
	}
	if err != nil || !reflect.DeepEqual(result, want) {
		t.Fatalf("projection mismatch: %#v %v", result, err)
	}
	one, err := ExtractFeatures(bytes.NewReader(b), int64(len(b)), "sites", 1)
	if err != nil || one.Stop != "limit" || len(one.Features) != 1 || one.Features[0].ID != 7 {
		t.Fatal("limit not enforced")
	}
}

func TestExtractAttributes(t *testing.T) {
	b := gpProjectionFixture(t, "attributes", "CREATE TABLE sites(txt TEXT, id INTEGER PRIMARY KEY, x INT, y REAL)")
	value := gpBE.AppendUint64(nil, math.Float64bits(-2.5))
	r := gpTestRecord("π", nil, -4, value)
	r[4] = 7
	gpTestLeaf(b, 5, r)
	set, err := ExtractFeatures(bytes.NewReader(b), int64(len(b)), "sites", 2)
	want := map[string]any{"txt": "π", "x": int64(-4), "y": -2.5}
	if err != nil || set.GeometryColumn != "" || len(set.Features) != 1 || set.Features[0].WKB != nil || !reflect.DeepEqual(set.Features[0].Values, want) {
		t.Fatalf("attributes: %#v %v", set, err)
	}
}

func TestOpenPagesAndPartialExtraction(t *testing.T) {
	b := append(gpProjectionFixture(t, "features", gpPointSQL), make([]byte, 1024)...)
	gpBE.PutUint32(b[28:], 7)
	root := b[4*512 : 5*512]
	clear(root)
	root[0] = 5
	gpBE.PutUint16(root[3:], 1)
	gpBE.PutUint16(root[5:], 507)
	gpBE.PutUint32(root[8:], 7)
	gpBE.PutUint16(root[12:], 507)
	gpBE.PutUint32(root[507:], 6)
	root[511] = 1
	for page := 6; page <= 7; page++ {
		gpTestLeaf(b, page, gpTestRecord(nil, gpPoint(), page, nil, nil, nil))
		p := b[(page-1)*512:]
		p[int(gpBE.Uint16(p[8:]))+1] = byte(page - 5)
	}
	raw, err := CapturePages(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	src, size, err := OpenPages(raw)
	if err != nil || size != int64(len(b)) {
		t.Fatal("sample failed to open")
	}
	raw[len(raw)-1] ^= 1
	if _, _, err := OpenPages(raw); err == nil {
		t.Fatal("accepted invalid sample")
	}
	clear(raw)
	dst := make([]byte, 12)
	if n, err := src.ReadAt(dst, 508); n != 12 || err != nil || !bytes.Equal(dst, b[508:520]) {
		t.Fatal("contiguous read")
	}
	if n, err := src.ReadAt(dst, 1020); n != 4 || err != io.EOF || !bytes.Equal(dst[:4], b[1020:1024]) {
		t.Fatal("partial read over hole")
	}
	if n, err := src.ReadAt(dst, 1024); n != 0 || err != io.EOF {
		t.Fatal("missing page")
	}
	if n, err := src.ReadAt(dst, 1536); n != 12 || err != nil || !bytes.Equal(dst, b[1536:1548]) {
		t.Fatal("read after hole")
	}
	saved, err := ExtractFeatures(src, size, "", 10)
	if err != nil || saved.Stop != "page_unavailable" || len(saved.Features) != 1 {
		t.Fatalf("expected partial sample: %#v %v", saved, err)
	}
	full, err := ExtractFeatures(bytes.NewReader(b), size, "", 10)
	if err != nil || full.Stop != "end" || len(full.Features) != 2 || !reflect.DeepEqual(saved.Features[0], full.Features[0]) {
		t.Fatal("different full record")
	}
}

func TestFeatureRefusals(t *testing.T) {
	b := gpProjectionFixture(t, "features", gpPointSQL)
	gpTestLeaf(b, 5, gpTestRecord(nil, gpPoint(), 7, nil, nil, nil))
	for _, tc := range []struct {
		name  string
		limit int
	}{
		{"", 0}, {"", 257}, {"other", 1}, {"gpkg_contents", 1}, {"layer_styles", 1},
	} {
		if _, err := ExtractFeatures(bytes.NewReader(b), int64(len(b)), tc.name, tc.limit); err == nil {
			t.Fatal("accepted query")
		}
	}
	for name, mutate := range map[string]func([]byte){
		"SRS":              func(b []byte) { gpTestLeaf(b, 4, gpTestRecord("sites", "geom", "POINT", 2, 0, 0)) },
		"wrong geometry":   func(b []byte) { gpTestLeaf(b, 4, gpTestRecord("sites", "geom", "POLYGON", 1, 0, 0)) },
		"wrong dimensions": func(b []byte) { gpTestLeaf(b, 4, gpTestRecord("sites", "geom", "POINT", 1, 1, 0)) },
		"nonfinite": func(b []byte) {
			p := gpPoint()
			binary.LittleEndian.PutUint64(p[13:], math.Float64bits(math.NaN()))
			gpTestLeaf(b, 5, gpTestRecord(nil, p, 7, nil, nil, nil))
		},
		"binary text":       func(b []byte) { gpTestLeaf(b, 5, gpTestRecord(nil, gpPoint(), 7, []byte{1}, nil, nil)) },
		"false primary key": func(b []byte) { gpTestLeaf(b, 5, gpTestRecord(1, gpPoint(), 7, nil, nil, nil)) },
		"wrong shape":       func(b []byte) { gpTestLeaf(b, 5, gpTestRecord(nil, gpPoint())) },
	} {
		c := bytes.Clone(b)
		mutate(c)
		if _, err := ExtractFeatures(bytes.NewReader(c), int64(len(c)), "", 2); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestFeatureDefinition(t *testing.T) {
	columns, pk := gpDefinition("CREATE TABLE t (\"x\"\"y\" TEXT(30) DEFAULT 'x,y', /* a */ [k] INTEGER, CONSTRAINT p PRIMARY KEY (k));", "t")
	if pk != 1 || len(columns) != 2 || columns[0].name != "x\"y" || columns[1].name != "k" {
		t.Fatal("quoted columns or nested expressions")
	}
	for _, s := range []string{
		"CREATE TABLE t (x INTEGER)", "CREATE TABLE t (x INT PRIMARY KEY)",
		"CREATE TABLE t (x INTEGER PRIMARY KEY DESC)",
		"CREATE TABLE t (x INTEGER PRIMARY KEY, X TEXT)",
		"CREATE TABLE t (x INTEGER PRIMARY KEY, y INT AS (x))",
		"CREATE TABLE t (x INTEGER PRIMARY KEY) WITHOUT ROWID",
		"CREATE TABLE t (x INTEGER PRIMARY KEY); SELECT 1",
		"CREATE TABLE t (x INTEGER PRIMARY KEY, 'unterminated)",
	} {
		if _, k := gpDefinition(s, "t"); k >= 0 {
			t.Errorf("accepted %s", s)
		}
	}
}

// A complete layer can live in an early schema leaf while unrelated
// definitions are out of range. Never expose an empty primary key name.
func TestFeaturePartialSchemaAndUnnamedKey(t *testing.T) {
	b := append(gpProjectionFixture(t, "features", "CREATE TABLE sites(\"\" INTEGER PRIMARY KEY,geom POINT,fid INTEGER)"), make([]byte, 512)...)
	gpBE.PutUint32(b[28:], 7)
	gpTestLeaf(b, 5, gpTestRecord(nil, gpPoint(), 42))
	leaf := b[5*512:]
	copy(leaf, b[:512])
	copy(leaf, b[100:116])
	clear(b[100:512])
	b[100] = 5
	gpBE.PutUint16(b[103:], 1)
	gpBE.PutUint16(b[105:], 507)
	gpBE.PutUint32(b[108:], 7)
	gpBE.PutUint16(b[112:], 507)
	gpBE.PutUint32(b[507:], 6)
	b[511] = 4
	got, err := ExtractFeatures(bytes.NewReader(b), 7*512, "", 5)
	if err != nil || got.Stop != "page_unavailable" || len(got.Features) != 1 || got.Features[0].ID != 1 || !reflect.DeepEqual(got.Features[0].Values, map[string]any{"fid": int64(42)}) {
		t.Fatalf("incomplete schema: %#v %v", got, err)
	}
	for _, sql := range []string{
		"CREATE TABLE sites (\"\" INTEGER)",
		"CREATE TABLE sites (id INTEGER PRIMARY KEY,\"\" TEXT)",
		"CREATE TABLE sites (\"\" INTEGER PRIMARY KEY,k INTEGER PRIMARY KEY)",
	} {
		if _, pk := gpDefinition(sql, "sites"); pk >= 0 {
			t.Errorf("accepted %s", sql)
		}
	}
}
