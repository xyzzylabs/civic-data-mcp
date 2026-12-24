package portaljoin

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func areaFromWKT(t *testing.T, s string) *area {
	t.Helper()
	g, status := parseArea(Row{"w": s}, Candidate{Fields: []string{"w"}, Kind: "wkt_polygon", CRS: spaceGeographic})
	if status != "" {
		t.Fatalf("%s: %s", status, s)
	}
	return g
}

const areaSquare = "POLYGON((1 41,2 41,2 42,1 42,1 41))"

func TestAreaDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name      string
		values    []any
		kind, crs string
		explicit  bool
	}{
		{"geometry", []any{nil, Row{"type": "MultiPolygon"}, Row{"type": "Polygon"}}, "polygon", spaceGeographic, false},
		{"geometry", []any{`{"type":"Polygon","coordinates":[]}`}, "polygon", spaceGeographic, false},
		{"a", []any{" \tSRID=4326;" + areaSquare}, "wkt_polygon", spaceGeographic, false},
		{"geom", []any{areaSquare}, "wkt_polygon", "", true},
		{"geometria_wgs84", []any{areaSquare}, "wkt_polygon", spaceGeographic, false},
		{"shape", []any{"SRID=25831;" + areaSquare}, "wkt_polygon", spaceUTM, false},
		{"shape", []any{"SRID=23031;" + areaSquare}, "", "", false},
		{"shape", []any{"SRID=4326;" + areaSquare, "SRID=25831;" + areaSquare}, "", "", false},
		{"shape", []any{"SRID=4326;" + areaSquare, areaSquare}, "", "", false},
		{"shape", []any{"SRID=4326;" + areaSquare, Row{"type": "Polygon"}}, "", "", false},
		{"geometria_wgs84", []any{"SRID=25831;" + areaSquare}, "", "", false},
		{"shape_epsg_25831", []any{Row{"type": "Polygon"}}, "", "", false},
		{"shape", []any{Row{"type": "Point"}, "POLYGONAL", "MULTIPOINT ((2 41))", "LINESTRING (2 41, 2 42)"}, "", "", false},
	} {
		var rows []Row
		for _, v := range tc.values {
			rows = append(rows, Row{tc.name: v})
		}
		cs := areaCandidates(rows, []Field{{Name: tc.name}})
		if tc.kind == "" {
			if len(cs) != 0 {
				t.Errorf("%+v: %+v", tc, cs)
			}
		} else if len(cs) != 1 || cs[0].Kind != tc.kind || cs[0].CRS != tc.crs || cs[0].ExplicitOnly != tc.explicit {
			t.Errorf("%+v: %+v", tc, cs)
		}
	}
	if cs := areaCandidates(nil, []Field{{Name: "z", Type: "multipolygon"}, {Name: "a", Type: "Polygon"}}); len(cs) != 2 || cs[0].Fields[0] != "a" {
		t.Fatal(cs)
	}
}

func TestAreaInputValidation(t *testing.T) {
	const coords = `[[[1,41],[2,41],[2,42],[1,42],[1,41]]]`
	geo := Candidate{Fields: []string{"g"}, Kind: "polygon", CRS: spaceGeographic}
	for _, tc := range []struct {
		value  any
		status string
	}{
		{nil, "missing"}, {"  ", "missing"},
		{`{"type":"Polygon","coordinates":` + coords + `}`, ""},
		{`{"type":"Polygon","coordinates":` + coords + `,"crs":{"type":"name","properties":{"name":"EPSG:4326"}}}`, ""},
		{`{"type":"Polygon","coordinates":` + coords + `,"crs":null}`, "invalid"},
		{`{"type":"Polygon","coordinates":` + coords + `,"crs":{"type":"name","properties":{"name":"EPSG:25831"}}}`, "invalid"},
		{`{"type":"Polygon","type":"Polygon","coordinates":` + coords + `}`, "invalid"},
		{`{"type":"Polygon","coordinates":[]}`, "invalid"},
		{`{"type":"Polygon","coordinates":[[[1,41],[1,42],[2,42],[2,41]]]}`, "invalid"},
		{`{"type":"Polygon","coordinates":[[[1,41],[2,42],[2,41],[1,42],[1,41]]]}`, "invalid"},
		{`{"type":"Polygon","coordinates":[[[1,41],[2,42],[1,41]]]}`, "invalid"},
		{`{"type":"Polygon","coordinates":[[[1,41],[2,42],[1,42,null],[1,41]]]}`, "invalid"},
		{`{"type":"Polygon","coordinates":[[[1,41],[2,42],[1,"42"],[1,41]]]}`, "invalid"},
		{`{"type":"Polygon","coordinates":[[[1,41,12],[2,42,12],[1,42,13],[1,41,12]]]}`, ""},
		{`{"type":"Polygon","coordinates":[[[1,41],[2,42],[1,42,13,0],[1,41]]]}`, "invalid"},
		{`{"type":"MultiPolygon","coordinates":[` + coords + `,[]]}`, "invalid"},
		{`{"type":"MultiPolygon","coordinates":[` + coords + `,` + coords + `]}`, "invalid"},
		{`{"type":"MultiPolygon","coordinates":[` + coords + `,[[[3,41],[4,41],[4,42],[3,42],[3,41]]]]}`, ""},
		{`{"type":"Polygon","coordinates":[[[41,1],[42,2],[42,1],[41,1]]]}`, "invalid"},
	} {
		g, why := parseArea(Row{"g": tc.value}, geo)
		if why != tc.status || (g == nil) != (why != "") {
			t.Errorf("%v: got %s, expected %s", tc.value, why, tc.status)
		}
	}
	c := Candidate{Fields: []string{"w"}, Kind: "wkt_polygon", CRS: spaceGeographic}
	for _, s := range []string{"POINT (2 41)", "POLYGON EMPTY", "MULTIPOLYGON EMPTY", "MULTIPOLYGON (EMPTY, ((1 41,2 41,2 42,1 42,1 41)))", "POLYGON((1 41,2 41,2 42,1 41),(3 41,4 41,4 42,3 41))", "POLYGON((1 41,2 41,2 42,1 42,1 41),(1.2 41.1,1.9 41.1,1.9 41.9,1.2 41.1),(1.4 41.2,1.5 41.2,1.5 41.3,1.4 41.2))", "SRID=25831;" + areaSquare, "POLYGON((1 41,2 41,2 400,1 41))", "POLYGON((1 41,2 41,2 NaN,1 41))", "POLYGON((1 41,2 41,2 42,1 42))", "POLYGON((" + strings.Repeat("1 41,", maxAreaVertices) + "1 41))"} {
		if _, why := parseArea(Row{"w": s}, c); why != "invalid" {
			t.Errorf("accepted %.80s", s)
		}
	}
	c.CRS = ""
	if _, why := parseArea(Row{"w": areaSquare}, c); why != "unresolved" {
		t.Fatal(why)
	}
	c.CRS = spaceUTM
	if g, why := parseArea(Row{"w": "SRID=25831;POLYGON((431733 4582441,431733 4582451,431743 4582451,431743 4582441,431733 4582441))"}, c); why != "" || math.Abs(g.box.MinX-2.18344) > 0.0001 || math.Abs(g.box.MinY-41.3906) > 0.0001 {
		t.Fatal(g, why)
	}
}

func TestAreaPointRelations(t *testing.T) {
	a := areaFromWKT(t, "MULTIPOLYGON (((1 41,2 41,2 42,1 42,1 41),(1.2 41.2,1.8 41.2,1.8 41.8,1.2 41.8,1.2 41.2)),((3 41,4 41,4 42,3 42,3 41)))")
	for _, tc := range []struct {
		p                  Point
		inside, onBoundary bool
	}{
		{Point{41.1, 1.1}, true, false}, {Point{41.5, 3.5}, true, false},
		{Point{41.5, 1.5}, false, false}, {Point{41.5, 2.5}, false, false},
		{Point{41.3, 1.2}, false, true}, {Point{41.5, 1}, false, true}, {Point{41, 1}, false, true},
	} {
		for _, rel := range []struct {
			name, reverse string
			want          bool
		}{
			{"intersects", "intersects", tc.inside || tc.onBoundary}, {"covers", "covered_by", tc.inside || tc.onBoundary},
			{"contains", "within", tc.inside}, {"touches", "touches", tc.onBoundary}, {"boundary_intersects", "boundary_intersects", tc.onBoundary},
			{"overlaps", "overlaps", false}, {"within", "contains", false}, {"covered_by", "covers", false},
		} {
			fw, ef := relateAreas(a, Point{}, nil, tc.p, rel.name)
			rev, er := relateAreas(nil, tc.p, a, Point{}, rel.reverse)
			if ef != nil || er != nil || fw != rel.want || rev != rel.want {
				t.Errorf("%v %s: %v %v %v %v", tc, rel.name, fw, ef, rev, er)
			}
		}
	}
	if _, err := relateAreas(nil, Point{}, nil, Point{}, "touches"); err == nil {
		t.Fatal("point pair")
	}
	if _, err := relateAreas(a, Point{}, a, Point{}, "custom"); err == nil {
		t.Fatal("unknown predicate")
	}
	if _, err := relateAreas(a, Point{}, nil, Point{}, "intersects"); err == nil {
		t.Fatal("invalid geographic point")
	}
	if raw, err := areaPointIntersection(Point{41.5, 1}); err != nil || string(raw) != `{"type":"Point","coordinates":[1,41.5]}` {
		t.Fatal(string(raw), err)
	}
}

func TestAreaOverlayRelations(t *testing.T) {
	a := areaFromWKT(t, areaSquare)
	for _, tc := range []struct {
		name, shape                         string
		inside, overlaps, touches, boundary bool
		geometry, boundaryGeometry          string
	}{
		{"hole-free containment", "POLYGON((1.1 41.1,1.2 41.1,1.2 41.2,1.1 41.2,1.1 41.1))", true, false, false, false, "Polygon", ""},
		{"overlap", "POLYGON((1.5 41.5,2.5 41.5,2.5 42.5,1.5 42.5,1.5 41.5))", false, true, false, true, "Polygon", "MultiPoint"},
		{"shared edge", "POLYGON((2 41,3 41,3 42,2 42,2 41))", false, false, true, true, "LineString", "LineString"},
		{"shared vertex", "POLYGON((2 42,3 42,3 43,2 43,2 42))", false, false, true, true, "Point", "Point"},
		{"disjoint", "POLYGON((3 41,4 41,4 42,3 42,3 41))", false, false, false, false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := areaFromWKT(t, tc.shape)
			for _, rel := range []struct {
				name, reverse string
				want          bool
			}{
				{"contains", "within", tc.inside}, {"covers", "covered_by", tc.inside}, {"overlaps", "overlaps", tc.overlaps},
				{"intersects", "intersects", tc.geometry != ""}, {"touches", "touches", tc.touches}, {"boundary_intersects", "boundary_intersects", tc.boundary},
			} {
				fw, ef := relateAreas(a, Point{}, b, Point{}, rel.name)
				rev, er := relateAreas(b, Point{}, a, Point{}, rel.reverse)
				if ef != nil || er != nil || fw != rel.want || rev != rel.want {
					t.Errorf("%s: %v %v %v %v", rel.name, fw, ef, rev, er)
				}
			}
			for _, overlay := range []struct {
				run  func(*area, *area) (json.RawMessage, error)
				want string
			}{{areaIntersection, tc.geometry}, {areaBoundaryIntersection, tc.boundaryGeometry}} {
				if overlay.want == "" {
					continue
				}
				raw, err := overlay.run(a, b)
				var obj Row
				if err != nil || json.Unmarshal(raw, &obj) != nil || obj["type"] != overlay.want {
					t.Fatal(string(raw), err)
				}
			}
		})
	}
}
