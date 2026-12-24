package portals

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestValenciaCSV(t *testing.T) {
	const base = "https://geoportal.valencia.es/apps/OpenData/"
	for _, suffix := range []string{
		"SociedadBienestar/SociedadBienestar__11.csv",
		"UrbanismoEInfraestructuras/edu_areas.csv",
		"MedioAmbiente/MedioAmbiente__8.csv",
		"Turismo/FALLAS_BARRACAS.csv",
		"Salud/Salud__158.csv",
		"Trafico/Trafico__235.csv",
	} {
		if !valenciaCSV(base + suffix) {
			t.Errorf("rejected CSV %s", suffix)
		}
	}
	for _, raw := range []string{
		"http://geoportal.valencia.es/apps/OpenData/Salud/a.csv",
		"https://user@geoportal.valencia.es/apps/OpenData/Salud/a.csv",
		"https://geoportal.valencia.es.example/apps/OpenData/Salud/a.csv",
		"https://geoportal.valencia.es:443/apps/OpenData/Salud/a.csv",
		base + "Unknown/a.csv", base + "a.csv", base + "Salud/a.csv?next=b",
		base + "Salud/a.csv#anchor", base + "Salud//a.csv", base + "Salud/sub/a.csv",
		base + "Salud/../a.csv", base + "Salud/%2e%2e%2fa.csv", base + "Salud/a%2fc.csv",
		base + "Salud/a.csv.zip", base + "Salud/a.shp", base + "Salud/a.csv\n",
		base + "Salud/" + strings.Repeat("x", 129) + ".csv",
	} {
		if valenciaCSV(raw) {
			t.Errorf("accepted unsafe or unsupported URL %q", raw)
		}
	}
}

func TestValenciaPortalScope(t *testing.T) {
	const url = "https://geoportal.valencia.es/apps/OpenData/SociedadBienestar/SociedadBienestar__11.csv"
	r := ckanResource{URL: url, Format: "CSV"}
	if !permitted("valencia", url) || r.mode("valencia", "") != "csv" || permitted("aoc", url) || r.mode("aoc", "") != "metadata" {
		t.Fatal("unexpected municipal GIS portal scope")
	}
	r.Format = "GeoJSON"
	if r.mode("valencia", "") != "metadata" {
		t.Fatal("accepted conflicting resource format")
	}
}

func TestValenciaMapScope(t *testing.T) {
	const prefix = "https://geoportal.valencia.es/server/rest/services/OPENDATA/"
	const endpoint = prefix + "Salud/MapServer/123/query?where=1=1&outFields=*&f=geojson"
	const projected = prefix + "UrbanismoEInfraestructuras/MapServer/322/query?where=1=1&outFields=" + valenciaHeritageFields + "&f=geojson"
	for _, raw := range []string{endpoint, projected} {
		r := ckanResource{Format: "GeoJSON", URL: raw}
		if r.mode("valencia", "") != "arcgis_geojson" || r.mode("aoc", "") != "metadata" {
			t.Fatal("incorrect route scope", raw)
		}
		r.Format = "CSV"
		if r.mode("valencia", "") != "metadata" {
			t.Fatal("inconsistent format", raw)
		}
	}
	for _, raw := range []string{
		endpoint + "&token=sample", endpoint + "#extra", strings.Replace(endpoint, "Salud", "../Salud", 1),
		strings.Replace(endpoint, "where=1=1", "where=1=2", 1), strings.Replace(endpoint, "123", "1%2F2", 1),
		strings.Replace(endpoint, "*", "name", 1), strings.Replace(projected, "322", "321", 1),
		strings.Replace(endpoint, "https://", "https://user@", 1), strings.Replace(endpoint, ".es/", ".es.example/", 1),
		strings.Replace(endpoint, "geojson", "json", 1),
	} {
		if (ckanResource{Format: "GeoJSON", URL: raw}).mode("valencia", "") != "metadata" {
			t.Fatal("accepted unexpected endpoint", raw)
		}
	}
	if !valenciaCSV(valenciaNoise) || valenciaCSV(valenciaNoise+"?x=1") || valenciaCSV(strings.Replace(valenciaNoise, "ruido", "otro", 1)) {
		t.Fatal("incorrect noise CSV scope")
	}
}

func TestValenciaArcGISPages(t *testing.T) {
	const base = "https://geoportal.valencia.es/server/rest/services/OPENDATA/Trafico/MapServer/17/query"
	const row = `{"type":"Feature","properties":{"name":"A"},"geometry":{"type":"Point","coordinates":[-0.37,39.46]}}`
	const fc = `{"type":"FeatureCollection","features":[` + row + `]`
	const address = base + "?where=1%3D1&outFields=*&outSR=4326&resultOffset=3&resultRecordCount=1&f=geojson"
	q := Request{Portal: "valencia", DatasetID: ckanPID, ResourceID: ckanRID, Limit: 1, Offset: 3}
	pkg := ckanSuccess(ckanFixture(fmt.Sprintf(`{"id":%q,"format":"GeoJSON","url":%q}`, ckanRID, base+"?where=1=1&outFields=*&f=geojson")))
	var data string
	reads := 0
	fetch := func(_ context.Context, raw string) ([]byte, error) {
		if raw == ckanSites["valencia"]+"/api/3/action/package_show?id="+ckanPID {
			return pkg, nil
		}
		if raw != address {
			t.Fatalf("unrecognized URL %s", raw)
		}
		reads++
		return []byte(data), nil
	}
	for _, flags := range []string{`,"exceededTransferLimit":true`, `,"properties":{"exceededTransferLimit":true}`, `,"exceededTransferLimit":true,"properties":{"exceededTransferLimit":true}`} {
		data = fc + flags + "}"
		got, err := ckan(t.Context(), "query", q, fetch)
		if err != nil || len(got.Rows) != 1 || got.Mode != "arcgis_geojson" || got.Rows[0]["name"] != "A" || got.Rows[0]["geometry"] == nil || !got.More || got.Total != nil {
			t.Fatal(got, err)
		}
	}
	for _, data = range []string{
		fc + `,"exceededTransferLimit":false,"properties":{"exceededTransferLimit":true}}`,
		fc + `,"exceededTransferLimit":null}`, fc + `,"exceededTransferLimit":"yes"}`,
		fc + `,"type":"FeatureCollection"}`, fc + `,"crs":{"type":"name","properties":{"name":"EPSG:25830"}}}`,
		`{"type":"FeatureCollection","features":[` + row + "," + row + `]}`,
		`{"type":"FeatureCollection","features":[],"exceededTransferLimit":true}`,
		`{"error":{"code":429}}`, `{"error":{"code":404}}`,
	} {
		if _, err := ckan(t.Context(), "query", q, fetch); err == nil {
			t.Errorf("accepted ambiguous page %s", data)
		}
	}
	data = fc + "}"
	q.Columns = []string{"name"}
	got, err := ckan(t.Context(), "query", q, fetch)
	if err != nil || got.More || got.Total != nil || len(got.Rows) != 1 || len(got.Rows[0]) != 1 || got.Rows[0]["name"] != "A" {
		t.Fatal(got, err)
	}
	before := reads
	q.Filters = map[string]string{"name": "A"}
	if _, err := ckan(t.Context(), "query", q, fetch); err == nil || reads != before {
		t.Fatal("filtered incomplete ArcGIS response")
	}
}
