package portaljoin

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"slices"
	"testing"
)

func spaceTestFields(names ...string) []Field {
	fields := make([]Field, len(names))
	for i, name := range names {
		fields[i].Name = name
	}
	return fields
}

func TestSpacePairs(t *testing.T) {
	for _, tc := range []struct {
		fields []Field
		want   []string
	}{
		{spaceTestFields("LONGITUD", "LATITUD"), []string{"LATITUD", "LONGITUD"}},
		{spaceTestFields("stationLatitude", "stationLongitude"), []string{"stationLatitude", "stationLongitude"}},
		{spaceTestFields("lng_origen", "lat_origen"), []string{"lat_origen", "lng_origen"}},
		{[]Field{{Name: "c1", Label: "Latitud"}, {Name: "c2", Label: "Longitud"}}, []string{"c1", "c2"}},
		{spaceTestFields("dest_lon", "origin_lat"), nil},
		{spaceTestFields("length", "plate", "flat", "lateral", "lat"), nil},
		{spaceTestFields("lat_epsg_3857", "lon_epsg_3857"), nil},
		{spaceTestFields("latitude", "not_longitude"), nil},
	} {
		got := spaceCandidates(nil, tc.fields)
		if tc.want == nil {
			if len(got) != 0 {
				t.Errorf("%v: unexpected candidates %+v", tc.fields, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Kind != "lat_lon" || got[0].CRS != spaceGeographic || got[0].ExplicitOnly || !slices.Equal(got[0].Fields, tc.want) {
			t.Errorf("%v: candidates %+v", tc.fields, got)
		}
	}
	fields := spaceTestFields("origin_lon", "origin_lat", "dest_lat", "dest_lon", "lat", "lon", "lng")
	first := spaceCandidates(nil, fields)
	slices.Reverse(fields)
	if len(first) != 4 || !reflect.DeepEqual(first, spaceCandidates(nil, fields)) || first[0].ExplicitOnly || first[1].ExplicitOnly || !first[2].ExplicitOnly || !first[3].ExplicitOnly {
		t.Fatalf("unstable or unsafe pairing: %+v", first)
	}
}

func TestSpaceNumbers(t *testing.T) {
	c := Candidate{Kind: "lat_lon", Fields: []string{"lat", "lon"}, CRS: spaceGeographic}
	for _, tc := range []struct {
		lat, lon any
		reason   string
	}{
		{" 41,98086826 ", json.Number("2.82418431"), ""},
		{40, 4, ""}, {43.5, 0.01, ""}, {41, 0, "invalid"},
		{"41,3.8", 2, "invalid"}, {"0x1.49p+5", 2, "invalid"}, {false, 2, "invalid"},
		{2, 41, "invalid"}, {41, -0.01, "invalid"}, {41, 4.1, "invalid"},
		{39.999, 2, "invalid"}, {43.501, 2, "invalid"},
		{math.Inf(-1), 2, "invalid"}, {41, math.NaN(), "invalid"},
		{nil, 2, "missing"}, {41, " \t", "missing"},
	} {
		p, why := parseSpace(Row{"lat": tc.lat, "lon": tc.lon}, c)
		if why != tc.reason {
			t.Errorf("(%v,%v): got %+v %q, want %q", tc.lat, tc.lon, p, why, tc.reason)
		}
	}
}

func TestSpaceStructured(t *testing.T) {
	for _, tc := range []struct {
		field, kind string
		value       any
		want        Point
	}{
		{"point", "geojson", Row{"type": "Point", "coordinates": []any{2.1, 41.25, 10}}, Point{Lat: 41.25, Lon: 2.1}},
		{"point", "geojson", Row{"type": "Point", "coordinates": []any{2.1, 41.25}, "crs": Row{"type": "name", "properties": Row{"name": "EPSG:4326"}}}, Point{Lat: 41.25, Lon: 2.1}},
		{"loc", "location", Row{"latitude": "41,25", "longitude": "2.1"}, Point{Lat: 41.25, Lon: 2.1}},
		{"centre_municipal", "lat_lon_text", "41.3825919,2.177333", Point{Lat: 41.3825919, Lon: 2.177333}},
		{"geom", "wkt", "srid=4326;Point(2.1 41.25)", Point{Lat: 41.25, Lon: 2.1}},
	} {
		row := Row{tc.field: tc.value}
		options := spaceCandidates([]Row{{}, row}, spaceTestFields(tc.field))
		if len(options) != 1 || options[0].Kind != tc.kind || options[0].ExplicitOnly {
			t.Fatalf("%s: %+v", tc.field, options)
		}
		if got, why := parseSpace(row, options[0]); why != "" || got != tc.want {
			t.Errorf("%s: %+v %q", tc.field, got, why)
		}
	}
	for _, tc := range []struct {
		kind string
		bad  any
	}{
		{"geojson", Row{"type": "Polygon", "coordinates": []any{2, 41}}},
		{"geojson", Row{"type": "Point", "coordinates": []any{41, 2}}},
		{"geojson", Row{"type": "Point", "coordinates": []any{2}}},
		{"geojson", Row{"type": "Point", "coordinates": []any{"2", "41"}}},
		{"geojson", Row{"type": "Point", "coordinates": []any{2, 41}, "crs": "legacy"}},
		{"geojson", Row{"type": "Point", "coordinates": []any{2, 41}, "crs": nil}},
		{"geojson", Row{"type": "Point", "coordinates": []any{2, 41}, "crs": Row{"type": "name", "properties": Row{"name": "EPSG:25831"}}}},
		{"geojson", Row{"type": "Point", "coordinates": []any{2, 41, math.NaN()}}},
		{"wkt", "SRID=25831;POINT (2 41)"}, {"wkt", "POINT (2 41) junk"},
		{"wkt", "POINT (2,41)"}, {"wkt", "MULTIPOINT (2 41)"},
		{"lat_lon_text", "2,41"}, {"lat_lon_text", "41,55,2,31"},
	} {
		if _, why := parseSpace(Row{"p": tc.bad}, Candidate{Fields: []string{"p"}, Kind: tc.kind, CRS: spaceGeographic}); why != "invalid" {
			t.Errorf("%s: accepted %+v", tc.kind, tc.bad)
		}
	}
}

func TestSpaceProjection(t *testing.T) {
	// UTM and geographic coordinates of the same municipal centre.
	const x, y = 408430.1857, 4596640.83
	for _, row := range []Row{
		{"X_EPSG_25831": x, "Y_EPSG_25831": y},
		{"ETRS89_UTM_31N_easting": x, "ETRS89_UTM_31N_northing": y},
		{"geom": "SRID=25831;POINT(408430.1857 4596640.83)"},
		{"geom_epsg25831": "POINT(408430.1857 4596640.83)"},
	} {
		var fields []Field
		for key := range row {
			fields = append(fields, Field{Name: key})
		}
		options := spaceCandidates([]Row{row}, fields)
		if len(options) != 1 || options[0].CRS != spaceUTM || options[0].ExplicitOnly {
			t.Fatalf("%v: %+v", row, options)
		}
		p, why := parseSpace(row, options[0])
		if why != "" || math.Abs(p.Lat-41.51617119) > 1e-7 || math.Abs(p.Lon-1.902601581) > 1e-7 {
			t.Errorf("%v: %+v %q", row, p, why)
		}
	}
	row := Row{"X": x, "Y": y, "x_etrs89": x, "y_etrs89": y, "geom": "POINT(408430.1857 4596640.83)"}
	options := spaceCandidates([]Row{row}, spaceTestFields("Y", "X", "x_etrs89", "y_etrs89", "geom"))
	if len(options) != 3 {
		t.Fatalf("missing explicit variants: %+v", options)
	}
	for _, c := range options {
		if !c.ExplicitOnly || c.CRS != "" {
			t.Errorf("inferred ambiguous CRS: %+v", c)
		}
		if _, why := parseSpace(row, c); why != "unresolved" {
			t.Errorf("missing unresolved CRS status: %+v", c)
		}
		c.CRS = spaceUTM
		if _, why := parseSpace(row, c); why != "" {
			t.Errorf("rejected declared CRS: %+v", c)
		}
	}
	for _, geom := range []string{"SRID=3857;POINT(2 41)", "SRID=4326;POINT(2 41)"} {
		if options := spaceCandidates([]Row{{"geom": geom}, {"geom": "SRID=25831;POINT(408430 4596640)"}}, spaceTestFields("geom")); len(options) != 0 {
			t.Errorf("inconsistent CRS allowed: %+v", options)
		}
	}
}

func TestSpaceDeclaredGeometry(t *testing.T) {
	point := Row{"type": "Point", "coordinates": []any{json.Number("2"), json.Number("41")}}
	wkt := "SRID=4326;POINT(2 41)"
	for _, tc := range []struct {
		input []Row
		label string
	}{
		{[]Row{{"p": point}}, "EPSG:25831"},
		{[]Row{{"p": wkt}}, "EPSG:25831"},
		{[]Row{{"p": wkt}, {"p": point}}, ""},
		{[]Row{{"p": point}, {"p": wkt}}, ""},
		{[]Row{{"p": Row{"type": "Polygon", "coordinates": []any{}}}}, ""},
	} {
		if options := spaceCandidates(tc.input, []Field{{Name: "p", Label: tc.label}}); len(options) > 0 {
			t.Errorf("unsafe geometry %+v: %+v", tc, options)
		}
	}
	for _, values := range [][]Row{{{"p": wkt}, {"p": "POINT(2 41)"}}, {{"p": "POINT(2 41)"}, {"p": wkt}}} {
		options := spaceCandidates(values, spaceTestFields("p"))
		if len(options) != 1 || !options[0].ExplicitOnly || options[0].CRS != "" {
			t.Fatalf("borrowed CRS from a different row: %+v", options)
		}
	}
}

// TestSpaceMunicipalCentres checks the full local Catalonia reference file,
// comparing independent published coordinate columns, not survey accuracy.
func TestSpaceMunicipalCentres(t *testing.T) {
	path := os.Getenv("CIVIC_CENTRES_SOURCE")
	if path == "" {
		t.Skip("set CIVIC_CENTRES_SOURCE to the 947-row municipal centres JSON")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rows []Row
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 947 {
		t.Fatalf("expected 947 reference centres, got %d", len(rows))
	}
	projected := Candidate{Fields: []string{"utm_x", "utm_y"}, Kind: "easting_northing", CRS: spaceUTM}
	geographic := Candidate{Fields: []string{"latitud", "longitud"}, Kind: "lat_lon", CRS: spaceGeographic}
	var worst float64
	seen := map[string]bool{}
	for i, row := range rows {
		id, _ := row["codi_municipi"].(string)
		if id == "" || seen[id] {
			t.Fatalf("missing or duplicate municipality at row %d", i+1)
		}
		seen[id] = true
		p, projectedErr := parseSpace(row, projected)
		ref, geographicErr := parseSpace(row, geographic)
		if projectedErr != "" || geographicErr != "" {
			t.Fatalf("municipality %s: projected=%q geographic=%q", id, projectedErr, geographicErr)
		}
		// Local tangent-plane approximation is sufficient at this tolerance.
		metres := 111320 * math.Hypot(p.Lat-ref.Lat, (p.Lon-ref.Lon)*math.Cos(ref.Lat*math.Pi/180))
		if metres > 0.01 {
			t.Fatalf("municipality %s differs by %.6f m", id, metres)
		}
		worst = math.Max(worst, metres)
	}
	t.Logf("%d municipalities, maximum coordinate discrepancy %.6f m", len(seen), worst)
}
