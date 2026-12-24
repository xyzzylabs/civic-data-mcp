package portals

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Public resources from the Valencia CKAN catalogue, accessed 2026-12-23.
// https://opendata.vlci.valencia.es/api/3/action/package_search?rows=1000&sort=name%20asc
// https://geoportal.valencia.es/apps/OpenData/SociedadBienestar/SociedadBienestar__11.csv
// https://mapas.valencia.es/WebsMunicipales/uploads/atmosferica/ruido.csv
const valenciaTopics = `(?:SociedadBienestar|UrbanismoEInfraestructuras|MedioAmbiente|Turismo|Salud|Trafico)`
const valenciaNoise = "https://mapas.valencia.es/WebsMunicipales/uploads/atmosferica/ruido.csv"

var valenciaFileURL = regexp.MustCompile(`^https://geoportal\.valencia\.es/apps/OpenData/` + valenciaTopics + `/[A-Za-z][A-Za-z0-9_]{0,127}\.csv$`)

func valenciaCSV(raw string) bool { return raw == valenciaNoise || valenciaFileURL.MatchString(raw) }

// Layer 322 publishes a fixed field list instead of a wildcard. Preserve that
// exact projection. Never evaluate arbitrary expressions or publisher filters.
// https://geoportal.valencia.es/server/rest/services/OPENDATA/SociedadBienestar/MapServer/14/query?where=1=1&outFields=*&f=geojson
const valenciaHeritageFields = "objectid,globalid,codigo,grado_prot,clave,categoria,barrio_num,distri_num,denominaci,planeamien,num_archiv,clave_cat,t_elemento,clase_suel,estado_tra,doc_pub,fecha_pub,fecha_apro,st_area(shape),st_length(shape)"

var valenciaMapURL = regexp.MustCompile(`^https://geoportal\.valencia\.es/server/rest/services/OPENDATA/(?:` +
	valenciaTopics + `/MapServer/[0-9]{1,4}/query\?where=1=1&outFields=\*|` +
	`UrbanismoEInfraestructuras/MapServer/322/query\?where=1=1&outFields=` + regexp.QuoteMeta(valenciaHeritageFields) + `)&f=geojson$`)

func valenciaMapRows(ctx context.Context, fetch Fetch, raw string, q Request) (Result, error) {
	if len(q.Filters) > 0 {
		return Result{}, fail("invalid_request", "ArcGIS GeoJSON pages do not support filters")
	}
	// The route was matched in full by valenciaMapURL. Regenerate the bounded
	// page parameters and explicitly request WGS84 GeoJSON.
	base, query, _ := strings.Cut(raw, "?")
	fields := strings.TrimSuffix(strings.TrimPrefix(query, "where=1=1&outFields="), "&f=geojson")
	limit := max(1, q.Limit)
	url := fmt.Sprintf("%s?where=1%%3D1&outFields=%s&outSR=4326&resultOffset=%d&resultRecordCount=%d&f=geojson", base, fields, q.Offset, limit)
	b, err := fetch(ctx, url)
	if err != nil {
		return Result{}, err
	}
	var page struct {
		Type                  string
		ExceededTransferLimit json.RawMessage
		Properties            struct{ ExceededTransferLimit json.RawMessage }
		Error                 *struct{ Code int }
	}
	if json.Unmarshal(b, &page) != nil {
		return Result{}, fail("schema_changed", "invalid ArcGIS GeoJSON")
	}
	if page.Error != nil {
		if page.Error.Code == 429 {
			return Result{}, fail("rate_limited", "ArcGIS rate limit reached. Retry later")
		}
		return Result{}, fail("fetch_failed", "ArcGIS rejected the GeoJSON request")
	}
	if page.Type != "FeatureCollection" {
		return Result{}, fail("schema_changed", "expected an ArcGIS GeoJSON feature collection")
	}
	// ArcGIS may repeat the transfer flag at two levels. Never infer that a
	// prefix is a complete layer from the size of the returned collection.
	a, c := string(page.ExceededTransferLimit), string(page.Properties.ExceededTransferLimit)
	if a != "" && c != "" && a != c {
		return Result{}, fail("schema_changed", "conflicting ArcGIS transfer limit indicators")
	}
	if a == "" {
		a = c
	}
	if a != "" && a != "true" && a != "false" {
		return Result{}, fail("schema_changed", "invalid ArcGIS transfer limit indicator")
	}
	local := q
	local.Offset = 0
	local.Limit = limit
	out, err := fileRows(b, "geojson", local)
	if err != nil {
		return Result{}, err
	}
	if out.More || a == "true" && len(out.Rows) < limit {
		return Result{}, fail("schema_changed", "ArcGIS returned an unexpected page size")
	}
	out.Mode = "arcgis_geojson"
	out.More = a == "true"
	out.Total = nil
	out.Note = "WGS84 GeoJSON from a paged ArcGIS request. The layer total is unknown. Fields reflect the returned sample."
	return out, nil
}
