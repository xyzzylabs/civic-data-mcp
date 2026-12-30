package resources

import (
	"bytes"
	"image/png"
	"net/url"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
	"github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"
)

func geoKind(s string) bool {
	switch s {
	case "wms", "wmts", "csw", "gpkg", "gpkg_layer":
		return true
	}
	return false
}

// Recheck only the bytes in the sample index. Discovery metadata, failed
// attempts and the provenance of a sparse page sample stay with the operator.
func checkGeo(r *Resource, raw []byte) payloadcheck.Report {
	bad := payloadcheck.Report{Level: "rejected", Reasons: []string{"invalid_spatial_sample"}}
	ok := func(level, why string, rows int) payloadcheck.Report {
		return payloadcheck.Report{Valid: true, Level: level, Reasons: []string{why}, Rows: rows}
	}
	if r.Kind == "gpkg_layer" {
		layer, err := fileprobe.ReplayLayer(raw)
		if err != nil || r.Name != layer.Layer {
			return bad
		}
		if layer.Kind == "raster" {
			return ok("cells", "geopackage_pixels", len(layer.Cells))
		}
		return ok("rows", "geopackage_"+layer.Kind, len(layer.Features))
	}
	if r.Kind == "gpkg" {
		level, n, why := fileprobe.ReplayPages(raw)
		if level != "rows" || n != 1 {
			return bad
		}
		if why == "geopackage_tile" {
			return ok("tile", why, 0)
		}
		return ok(level, why, n)
	}
	u, err := url.Parse(r.URL)
	if err != nil || u.Fragment != "" {
		return bad
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return bad
	}
	q := map[string]string{}
	for k, v := range params {
		key := strings.ToUpper(k)
		if _, found := q[key]; found || len(v) != 1 {
			return bad
		}
		q[key] = v[0]
	}
	if !strings.EqualFold(q["SERVICE"], r.Kind) {
		return bad
	}
	switch r.Kind {
	case "csw":
		n, e := fileprobe.CatalogueRecords(raw)
		if !strings.EqualFold(q["REQUEST"], "GetRecords") || e != nil || n == 0 {
			return bad
		}
		return ok("catalogue", "catalogue_records", n)
	case "wms", "wmts":
		if q["FORMAT"] != "image/png" || len(raw) > 2<<20 {
			return bad
		}
		cfg, e := png.DecodeConfig(bytes.NewReader(raw))
		if e != nil {
			return bad
		}
		if r.Kind == "wms" {
			if !strings.EqualFold(q["REQUEST"], "GetMap") || q["LAYERS"] == "" || q["WIDTH"] != strconv.Itoa(cfg.Width) || q["HEIGHT"] != strconv.Itoa(cfg.Height) {
				return bad
			}
		} else if !strings.EqualFold(q["REQUEST"], "GetTile") || q["LAYER"] == "" || q["TILEMATRIXSET"] == "" || q["TILEMATRIX"] == "" || q["TILECOL"] == "" || q["TILEROW"] == "" {
			return bad
		}
		level, n, why := fileprobe.MapImage(raw, cfg.Width, cfg.Height)
		if level != "map" || n != 1 {
			return bad
		}
		return ok(level, why, 0)
	}
	return bad
}
