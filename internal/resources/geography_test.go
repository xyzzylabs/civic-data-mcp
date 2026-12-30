package resources

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestGeoChecks(t *testing.T) {
	var p bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(1, 1, color.White)
	if err := png.Encode(&p, img); err != nil {
		t.Fatal(err)
	}
	const wms = "SERVICE=WMS&REQUEST=GetMap&LAYERS=example&WIDTH=3&HEIGHT=2&FORMAT=image/png"
	const wmts = "SERVICE=WMTS&REQUEST=GetTile&LAYER=example&TILEMATRIXSET=web&TILEMATRIX=1&TILECOL=1&TILEROW=0&FORMAT=image/png"
	const csw = "service=CSW&request=GetRecords"
	xml := []byte(`<GetRecordsResponse xmlns="http://www.opengis.net/cat/csw/2.0.2" xmlns:d="http://purl.org/dc/elements/1.1/"><SearchResults><BriefRecord><d:identifier>a</d:identifier></BriefRecord></SearchResults></GetRecordsResponse>`)
	for _, tc := range []struct {
		kind, q string
		raw     []byte
		level   string
		rows    int
	}{
		{"wms", wms, p.Bytes(), "map", 0},
		{"wmts", wmts, p.Bytes(), "map", 0},
		{"csw", csw, xml, "catalogue", 1},
		{"csw", csw, p.Bytes(), "rejected", 0},
		{"wms", wms + "&width=3", p.Bytes(), "rejected", 0},
		{"wms", strings.Replace(wms, "WIDTH=3", "WIDTH=2", 1), p.Bytes(), "rejected", 0},
		{"wmts", wms, p.Bytes(), "rejected", 0},
		{"wmts", wmts, xml, "rejected", 0},
		{"gpkg", "", []byte("GPP1"), "rejected", 0},
	} {
		r := Resource{ID: "sample", Kind: tc.kind, URL: "https://example.org/r?" + tc.q, Capture: &Capture{SHA: snapshot.Hash(tc.raw), Scope: "sample", AccessDate: "2024-01-01"}}
		if !r.valid(true) || r.valid(false) {
			t.Fatal("sample scope", tc.kind)
		}
		result := checkGeo(&r, tc.raw)
		if result.Level != tc.level || result.Rows != tc.rows || result.Valid != (tc.level != "rejected") {
			t.Fatal(tc, result)
		}
		for _, scope := range []string{"prefix", "file"} {
			r.Capture.Scope = scope
			if r.valid(true) {
				t.Fatal("misleading scope", scope)
			}
		}
	}
}
