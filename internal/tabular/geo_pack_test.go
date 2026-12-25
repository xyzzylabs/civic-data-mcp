package tabular

import (
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestGeoPackProjection(t *testing.T) {
	p := &snapshot.Profile{City: "demo", Title: "Test", Columns: []string{"name", "north", "geometry", "east", "n"}, Latitude: "north", Longitude: "east"}
	m := snapshot.Manifest{Input: snapshot.Pin{File: "sites.geojson"}, Profile: p}
	const source = `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"A","n":123456789012345678.01},"geometry":{"type":"Point","coordinates":[2,41]}}]}`
	if err := ValidateProfile(m.Input.File, p); err != nil {
		t.Fatal(err)
	}
	idx, err := scan(m, []byte(source), func(row []string) error {
		if !slices.Equal(row, []string{"A", "41", `{"type":"Point","coordinates":[2,41]}`, "2", "123456789012345678.01"}) {
			t.Fatal(row)
		}
		return nil
	})
	if err != nil || idx.Rows != 1 {
		t.Fatal(idx, err)
	}
	missing := strings.Replace(source, `{"type":"Point","coordinates":[2,41]}`, `null`, 1)
	if idx, err := scan(m, []byte(missing), nil); err != nil || !slices.Equal(idx.Empty, []int{0, 1, 1, 1, 0}) {
		t.Fatal(idx, err)
	}
	for _, tc := range [][2]string{
		{`"features":`, `"crs":null,"features":`}, {`"properties":`, `"crs":{},"properties":`}, {`"coordinates":`, `"crs":{},"coordinates":`},
		{`[2,41]`, `[null,41]`}, {`[2,41]`, `[2,91]`}, {`[2,41]`, `[181,0]`}, {`[2,41]`, `["2",41]`},
		{`"name":"A"`, `"name":"A","name":"B"`}, {`"name":"A"`, `"name":[]`}, {`"name":"A"`, `"name":"A","east":2`},
		{`"name":"A"`, `"name":"A","geometry":null`}, {`"name":"A",`, ``}, {`"Feature"`, `"Unknown"`},
		{`"Point","coordinates":[2,41]`, `"Polygon","coordinates":[[[2,41],[3,41],[3,42],[2,41]]]`},
	} {
		bad := strings.Replace(source, tc[0], tc[1], 1)
		if _, err := scan(m, []byte(bad), nil); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	p.Columns = []string{"name", "north", "east", "n"}
	if err := ValidateProfile(m.Input.File, p); err == nil {
		t.Error("allowed missing geometry column")
	}
}
func TestGeoPackAreas(t *testing.T) {
	p := &snapshot.Profile{City: "demo", Title: "Areas", Columns: []string{"id", "geometry"}}
	m := snapshot.Manifest{Input: snapshot.Pin{File: "zones.geojson"}, Profile: p}
	const source = `{"features":[{"type":"Feature","properties":{"id":"002"},"geometry":{"type":"MultiPolygon","coordinates":[[[[2,41],[3,41],[3,42],[2,41]]]]}}],"type":"FeatureCollection"}`
	if idx, err := scan(m, []byte(source), nil); err != nil || idx.Rows != 1 {
		t.Fatal(idx, err)
	}
	for _, bad := range []string{strings.Replace(source, "[3,42]", "[3,41]", 1), strings.Replace(source, "[2,41]", "[2,42]", 1), source + source} {
		if _, err := scan(m, []byte(bad), nil); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
