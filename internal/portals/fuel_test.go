package portals

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func fuelFixture(t *testing.T, rows ...map[string]string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"Fecha": "23/12/2026 19:26:51", "ResultadoConsulta": "OK", "ListaEESSPrecio": rows,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func stationFixture(id, city string) map[string]string {
	row := map[string]string{"IDEESS": id, "IDCCAA": "09", "IDProvincia": "08", "Municipio": city, "IDMunicipio": "881", "Latitud": "41,4", "Longitud (WGS84)": "2,15"}
	for _, f := range fuelPrices {
		row[f.Label] = ""
	}
	row["Precio Gasolina 95 E5"] = "1,399"
	return row
}

func TestFuelCatalogueAndFailureBeforeFetch(t *testing.T) {
	never := func(context.Context, string) (payload, error) {
		t.Fatal("unexpected network read")
		return payload{}, nil
	}
	q := Request{Portal: "miteco", Query: "gasolineres"}
	got, _, err := execute(t.Context(), "search", q, never)
	if err != nil || got.Mode != "curated_catalog" || len(got.Datasets) != 1 || got.Datasets[0].ID != "estaciones-terrestres" {
		t.Fatal(got, err)
	}
	q.Query = ""
	q.DatasetID = got.Datasets[0].ID
	described, _, err := execute(t.Context(), "describe", q, never)
	if err != nil || !reflect.DeepEqual(got.Datasets, described.Datasets) {
		t.Fatal(described, err)
	}
	for _, invalid := range []Request{
		{Portal: "miteco", DatasetID: "unknown"},
		{Portal: "miteco", DatasetID: q.DatasetID, ResourceID: "foo"},
		{Portal: "miteco", DatasetID: q.DatasetID, Filters: map[string]string{"province_id": "08"}},
		{Portal: "miteco", DatasetID: q.DatasetID, Columns: []string{"unknown"}},
	} {
		if _, _, err := execute(t.Context(), "query", invalid, never); err == nil {
			t.Fatal(invalid)
		}
	}
}

func TestFuelMunicipalPricesAndMissingPoint(t *testing.T) {
	first := stationFixture("1", "Barcelona")
	noPoint := stationFixture("2", "Barcelona")
	noPoint["Latitud"], noPoint["Longitud (WGS84)"] = "0,000000", "0,000000"
	other := stationFixture("3", "Abrera")
	other["IDMunicipio"] = "861"
	read := nationalFixture(fuelFixture(t, other, first, noPoint))
	q := Request{Portal: "miteco", DatasetID: "estaciones-terrestres", Limit: 1, Filters: map[string]string{"municipality": "Barcelona"}}
	r, in, err := execute(t.Context(), "query", q, read)
	if err != nil || len(in) != 1 || in[0].URL != fuelURL || *r.Total != 2 || *r.NextOffset != 1 {
		t.Fatal(r, err)
	}
	row := r.Rows[0]
	if row["gasoline_95_e5"] != 1.399 || row["diesel_a"] != nil || row["latitude"] != 41.4 || row["longitude"] != 2.15 || row["date"] != "2026-12-23" || row["timestamp"] != "2026-12-23T19:26:51" {
		t.Fatal(row)
	}
	q.Offset = 1
	q.Columns = []string{"latitude", "longitude", "station_id"}
	r, _, err = execute(t.Context(), "query", q, read)
	if err != nil || r.More || !reflect.DeepEqual(r.Rows[0], map[string]any{"station_id": "2", "latitude": nil, "longitude": nil}) {
		t.Fatal(r, err)
	}
}

func TestFuelRejectsMalformedFeed(t *testing.T) {
	for field, value := range map[string]string{
		"IDCCAA": "10", "Municipio": "", "IDMunicipio": "", "Latitud": "99,9", "Longitud (WGS84)": "NaN", "Precio Gasoleo A": "-1",
	} {
		s := stationFixture("1", "Barcelona")
		s[field] = value
		if _, err := fuelRows([]byte(fuelFixture(t, s))); err == nil {
			t.Fatal("accepted", field)
		}
	}
	s := stationFixture("1", "Barcelona")
	if _, err := fuelRows([]byte(fuelFixture(t, s, s))); err == nil {
		t.Fatal("accepted duplicate station")
	}
	delete(s, "Precio Gasoleo A")
	if _, err := fuelRows([]byte(fuelFixture(t, s))); err == nil {
		t.Fatal("accepted missing fuel field")
	}
}
