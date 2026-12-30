package portals

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

const (
	ckanPID    = "00000000-0000-0000-0000-000000000001"
	ckanRID    = "00000000-0000-0000-0000-000000000002"
	ckanOther  = "00000000-0000-0000-0000-000000000003"
	ckanDS     = `{"id":"` + ckanRID + `","name":"Weather","format":"CSV","datastore_active":true}`
	ckanOpaque = `{"id":"` + ckanOther + `","name":"Boundaries","format":"SHP"}`
)

func ckanFixture(resources string) string {
	return `{"id":"` + ckanPID + `","name":"rain","title":"Rainfall","metadata_modified":"2025-01-01","organization":{"title":"Weather office"},"license_id":"test","resources":[` + resources + `]}`
}
func ckanSuccess(v string) []byte { return []byte(`{"success":true,"result":` + v + `}`) }

func TestCKANCatalogueAndResourceIdentity(t *testing.T) {
	for portal, site := range ckanSites {
		t.Run(portal, func(t *testing.T) {
			pkg := ckanFixture(ckanDS + "," + ckanOpaque)
			base := site + "/api/3/action/"
			fetch := func(_ context.Context, raw string) ([]byte, error) {
				u, err := url.Parse(raw)
				if err != nil || !strings.HasPrefix(raw, base) {
					t.Fatal(raw)
				}
				if strings.HasSuffix(u.Path, "/package_search") {
					if u.Query().Get("q") != "pluja abril" || u.Query().Get("start") != "1" || u.Query().Get("sort") != "name asc" {
						t.Fatal(raw)
					}
					return ckanSuccess(`{"count":3,"results":[` + pkg + `]}`), nil
				}
				if raw != base+"package_show?id="+ckanPID && raw != base+"package_show?id=rain" {
					t.Fatal(raw)
				}
				return ckanSuccess(pkg), nil
			}
			q := Request{Portal: portal, Query: "pluja abril", Limit: 1, Offset: 1}
			got, err := ckan(t.Context(), "search", q, fetch)
			if err != nil || *got.Total != 3 || !got.More || len(got.Datasets) != 1 {
				t.Fatal(got, err)
			}
			d := got.Datasets[0]
			if d.ID != ckanPID || d.URL != site+"/dataset/rain" || d.Publisher != "Weather office" || d.License != "test" || d.Resources[0].Mode != "ckan_datastore" || d.Resources[1].Mode != "metadata" {
				t.Fatal(d)
			}
			q.Query = ""
			q.DatasetID = ckanPID
			desc, err := ckan(t.Context(), "describe", q, fetch)
			if err != nil || *desc.Total != 2 || desc.More || len(desc.Datasets[0].Resources) != 1 || desc.Datasets[0].Resources[0].ID != ckanOther {
				t.Fatal(desc, err)
			}
			q.DatasetID = "rain"
			for _, id := range []string{"", "00000000-0000-0000-0000-000000000004", ckanOther} {
				q.ResourceID = id
				if _, err := ckan(t.Context(), "query", q, fetch); err == nil {
					t.Fatalf("accepted ambiguous, unbound or opaque resource %q", id)
				}
			}
		})
	}
}

func TestPortUsesItsOwnCKANHost(t *testing.T) {
	const root = "https://opendata.portdebarcelona.cat"
	if route("port") == nil || ckanSites["port"] != root || !permitted("port", root+"/api/3/action/package_search") {
		t.Fatal("Port de Barcelona is not registered")
	}
	if permitted("barcelona", root) || permitted("port", ckanSites["barcelona"]) || permitted("port", "http://opendata.portdebarcelona.cat") {
		t.Fatal("port and city endpoints must stay separate and HTTPS-only")
	}
	r := ckanResource{ID: ckanRID, URL: root + "/dataset/" + ckanPID + "/resource/" + ckanRID + "/download/file.csv", Format: "CSV"}
	if r.mode("port", ckanPID) != "csv" || r.mode("barcelona", ckanPID) != "metadata" || r.mode("port", ckanOther) != "metadata" {
		t.Fatal("file must be bound to the port dataset")
	}
	r.Active = true
	if r.mode("port", ckanPID) != "ckan_datastore" {
		t.Fatal("expected a direct DataStore query")
	}
}

func TestCKANDataStore(t *testing.T) {
	const page = `{"resource_id":"` + ckanRID + `","limit":1,"offset":1,"total":3,"fields":[{"id":"_id","type":"int"},{"id":"District","type":"text"},{"id":"MM","type":"numeric"}],"records":[{"_id":2,"District":"A&B","MM":0}]}`
	q := Request{Portal: "aoc", DatasetID: "rain", Limit: 1, Offset: 1, Columns: []string{"MM"}, Filters: map[string]string{"District": "A&B"}}
	run := func(page string) (Result, error) {
		return ckan(t.Context(), "query", q, func(_ context.Context, raw string) ([]byte, error) {
			if strings.Contains(raw, "/package_show?") {
				return ckanSuccess(ckanFixture(ckanDS)), nil
			}
			u, err := url.Parse(raw)
			if err != nil || u.Path != "/api/3/action/datastore_search" {
				t.Fatal(raw)
			}
			args := u.Query()
			if args.Get("resource_id") != ckanRID || args.Get("limit") != "1" || args.Get("offset") != "1" || args.Get("sort") != "_id asc" || args.Get("filters") != `{"District":"A\u0026B"}` {
				t.Fatal(raw)
			}
			return ckanSuccess(page), nil
		})
	}
	result, err := run(page)
	if err != nil || *result.Total != 3 || !result.More || len(result.Rows) != 1 || len(result.Rows[0]) != 1 || result.Rows[0]["MM"] != json.Number("0") {
		t.Fatal(result, err)
	}
	for _, bad := range []string{
		strings.Replace(page, ckanRID, ckanOther, 1),
		strings.Replace(page, `"offset":1`, `"offset":0`, 1),
		strings.Replace(page, `"total":3`, `"total":1`, 1),
		strings.Replace(page, "A&B", "C", 1),
		strings.Replace(page, `"MM":0`, `"unknown":0`, 1),
		strings.Replace(page, `"MM":0`, `"MM":0,"MM":1`, 1),
	} {
		if _, err := run(bad); err == nil {
			t.Fatalf("accepted unexpected CKAN page %s", bad)
		}
	}
	q.Columns = []string{"unknown"}
	if _, err := run(page); err == nil {
		t.Fatal("unknown projection accepted")
	}
}

func TestCKANFieldPage(t *testing.T) {
	q := Request{Portal: "barcelona", DatasetID: ckanPID, ResourceID: ckanRID, Offset: 1, Limit: 1}
	result, err := ckan(t.Context(), "describe", q, func(_ context.Context, raw string) ([]byte, error) {
		if strings.Contains(raw, "package_show") {
			return ckanSuccess(ckanFixture(ckanDS)), nil
		}
		if !strings.Contains(raw, "limit=0&offset=0") {
			t.Fatal(raw)
		}
		return ckanSuccess(`{"resource_id":"` + ckanRID + `","limit":0,"offset":0,"fields":[{"id":"_id"},{"id":"Rain"},{"id":"Temperature"}],"records":[]}`), nil
	})
	if err != nil || len(result.Rows) != 0 || *result.Total != 3 || !result.More || len(result.Datasets[0].Fields) != 1 || result.Datasets[0].Fields[0].Name != "Rain" {
		t.Fatal(result, err)
	}
}

func TestCKANFileEndpoints(t *testing.T) {
	for _, item := range []struct{ portal, raw, canonical string }{
		{"girona", "https://terra.girona.cat/opendata/storage/f/2025-01-01T10%3A30/values.csv", "https://terra.girona.cat/opendata/storage/f/2025-01-01T10:30/values.csv"},
		{"girona", "https://cdn.girona.cat/umat/file.csv", ""},
		{"aoc", "https://dadesobertes.seu-e.cat/csv/example/values.csv", ""},
		{"reus", "https://opendata.reus.cat/dataset/" + ckanPID + "/resource/" + ckanRID + "/download/rain.csv", ""},
		{"barcelona", "https://opendata-ajuntament.barcelona.cat/data/dataset/" + ckanPID + "/resource/" + ckanRID + "/download", ""},
	} {
		q := Request{Portal: item.portal, DatasetID: ckanPID, ResourceID: ckanRID, Limit: 1, Filters: map[string]string{"Nom": "Pluja"}}
		result, err := ckan(t.Context(), "query", q, func(_ context.Context, raw string) ([]byte, error) {
			if strings.Contains(raw, "package_show") {
				return ckanSuccess(ckanFixture(fmt.Sprintf(`{"id":%q,"format":"CSV","url":%q}`, ckanRID, item.raw))), nil
			}
			if item.canonical == "" {
				item.canonical = item.raw
			}
			if raw != item.canonical || !permitted(q.Portal, raw) {
				t.Fatal(raw)
			}
			return []byte("\ufeffNom;Valor\r\nPluja;0\r\nTemperatura;20\r\n"), nil
		})
		if err != nil || result.Mode != "csv" || *result.Total != 1 || result.Rows[0]["Valor"] != "0" || result.Datasets[0].ID != ckanPID || len(result.Datasets[0].Fields) != 2 {
			t.Fatal(result, err)
		}
	}
	for _, raw := range []string{
		"http://cdn.girona.cat/umat/test.csv", "https://cdn.girona.cat/umat/../test.csv", "https://cdn.girona.cat/umat/%2e%2e/test.csv",
		"https://cdn.girona.cat/umat/%252e/test.csv", "https://cdn.girona.cat/umat/test.csv?key=1",
		"https://cdn.girona.cat/umat/test.csv#x", "https://cdn.girona.cat/private/values.csv", "https://cdn.girona.cat.example/umat/other.csv",
		"https://terra.girona.cat/opendata/dataset/" + ckanPID + "/resource/" + ckanOther + "/download",
	} {
		if (ckanResource{ID: ckanRID, URL: raw, Format: "CSV"}).mode("girona", ckanPID) != "metadata" {
			t.Fatal("unapproved file", raw)
		}
	}
}

func TestBarcelonaBoundaryFiles(t *testing.T) {
	id := "808daafa-d9ce-48c0-925a-fa5afdb1ed41"
	r := ckanResource{ID: "75197dfe-0306-4c5e-9643-34948af07fb6", Format: "JSON", Name: "BarcelonaCiutat_Barris.json"}
	r.URL = ckanSites["barcelona"] + "/dataset/" + id + "/resource/" + r.ID + "/download"
	if got := ckanFileURL("barcelona", id, r); got != "https://opendata-ajuntament.barcelona.cat/resources/bcn/EstadisticaUnitatsAdministratives/BarcelonaCiutat_Barris.json" || !permitted("barcelona", got) {
		t.Fatal(got)
	}
	r.Name = "alternative.json"
	if got := ckanFileURL("barcelona", id, r); got != r.URL {
		t.Fatal(got)
	}
}
