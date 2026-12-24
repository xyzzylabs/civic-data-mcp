package portals

import (
	"fmt"
	"testing"
)

func TestGeoJSONCoordinateDeclarations(t *testing.T) {
	const collection = `{"type":"FeatureCollection",%s"features":[{"type":"Feature",%s"properties":{"name":"A"},"geometry":{ %s"type":"Point","coordinates":[2,41]}}]}`
	const wgs = `"crs":{"type":"name","properties":{"name":"EPSG:4326"}},`
	const projected = `"crs":{"type":"name","properties":{"name":"EPSG:25831"}},`
	const crs84 = `"crs":{"type":"name","properties":{"name":"urn:ogc:def:crs:OGC:1.3:CRS84"}},`
	for _, tc := range []struct {
		label, collection, feature, point string
		valid                             bool
	}{
		{"RFC 7946", "", "", "", true},
		{"CRS84", crs84, "", "", true},
		{"EPSG URN", `"crs":{"type":"name","properties":{"name":"urn:ogc:def:crs:EPSG::4326"}},`, "", "", true},
		{"legacy code", "", `"crs":{"type":"EPSG","properties":{"code":4326}},`, "", true},
		{"point WGS84", "", "", wgs, true},
		{"projected collection", projected, "", "", false},
		{"projected feature", wgs, projected, "", false},
		{"projected geometry", crs84, "", projected, false},
		{"conflicting declarations", projected, wgs, wgs, false},
		{"unknown collection", `"crs":null,`, "", "", false},
		{"unknown feature", "", `"crs":null,`, "", false},
		{"unknown geometry", "", "", `"crs":null,`, false},
		{"empty declaration", `"crs":{},`, "", "", false},
		{"linked CRS", `"crs":{"type":"link","properties":{"href":"https://example.org/crs"}},`, "", "", false},
		{"similar identifier", `"crs":{"type":"name","properties":{"name":"XYEPSG:4326"}},`, "", "", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			raw := []byte(fmt.Sprintf(collection, tc.collection, tc.feature, tc.point))
			for _, columns := range [][]string{nil, {"geometry"}} {
				got, err := fileRows(raw, "geojson", Request{Limit: 1, Columns: columns})
				if tc.valid {
					if err != nil || len(got.Rows) != 1 || got.Rows[0]["geometry"] == nil {
						t.Fatalf("expected a geometry: %+v %v", got, err)
					}
				} else if err == nil {
					t.Fatalf("discarded unsupported CRS: %+v", got)
				}
			}
			// The non-spatial projection should still replay without changing values.
			got, err := fileRows(raw, "application/json", Request{Limit: 1, Columns: []string{"name"}})
			if err != nil || len(got.Rows) != 1 || len(got.Rows[0]) != 1 || got.Rows[0]["name"] != "A" {
				t.Fatalf("expected projected properties: %+v %v", got, err)
			}
		})
	}
}
