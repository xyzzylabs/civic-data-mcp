package indicators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
)

func TestSemanticFieldHints(t *testing.T) {
	for _, tc := range []struct{ name, declared, id, role, unit string }{
		{"_id", "numeric", "identifier", "identifier", ""},
		{"codi_municipi", "numeric", "municipality_code", "identifier", ""},
		{"CÓDIGO_ESTACION", "integer", "station_code", "identifier", ""},
		{"Municipality", "Text", "municipality", "dimension", ""},
		{"geo_epgs_4326_lat", "Number", "latitude", "geometry", ""},
		{"district_shapes", "MultiPolygon", "geometry", "geometry", ""},
		{"INDICATOR_unit", "text", "unit", "dimension", ""},
		{"HOUR_label", "text", "label", "record", ""},
		{"YEAR", "category", "year", "time", ""},
		{"any", "Text", "year", "time", ""},
		{"data", "Calendar Date", "temporal_field", "time", ""},
		{"Hora", "integer", "hour", "time", ""},
		{"status", "integer", "status", "category", ""},
		{"value", "Number", "value", "record", ""},
		{"VALOR", "numeric", "value", "record", ""},
		{"diesel_id", "double", "identifier", "identifier", ""},
		{"  Temperature (°C) ", "text", "temperature", "measurement", "degC"},
		{"TemperaturaºC", "number", "temperature", "measurement", "degC"},
		{"temperature_f", "float64", "temperature", "measurement", "degF"},
		{"temperatura", "double", "temperature", "measurement", ""},
		{"NO2 (µg/m³)", "numeric", "no2", "measurement", "ug/m3"},
		{"NO2 (mg/m3)", "numeric", "no2", "measurement", "mg/m3"},
		{"PM2.5", "Number", "pm25", "measurement", ""},
		{"Precipitación_mm", "numeric", "precipitation", "measurement", "mm"},
		{"rainfall_mm/h", "numeric", "precipitation", "measurement", "mm/h"},
		{"humedad relativa (%)", "numeric", "relative_humidity", "measurement", "%"},
		{"longitud_metres", "float8", "length", "measurement", "m"},
		{"Superfície (ha)", "double", "area", "measurement", "ha"},
		{"Superficie_m²", "numeric", "area", "measurement", "m2"},
		{"en_millions_d_euros", "text", "amount", "measurement", "million EUR"},
		{"Import_Euros", "numeric", "amount", "measurement", "EUR"},
		{"Kg / hab / dia", "numeric", "mass_per_resident_day", "measurement", "kg/person/day"},
		{"energy_MWh", "numeric", "energy", "measurement", "MWh"},
		{"consum_kWh", "numeric", "consumption", "measurement", "kWh"},
		{"velocitat_km_h", "double", "speed", "measurement", "km/h"},
		{"VIAJEROS_SUBIDOS", "integer", "boardings", "measurement", ""},
		{"VIAJEROS_BAJADOS", "integer", "alightings", "measurement", ""},
		{"viajeros_km", "integer", "passenger_distance", "measurement", "passenger-km"},
	} {
		got := fieldSemantic(tc.name, tc.declared)
		if got.ID != tc.id || got.Role != tc.role || got.Unit != tc.unit || got.Field != tc.name || got.Label == "" || got.Grain != "" || got.Universe != "" || got.Method != "" || got.Quality != "" {
			t.Errorf("%s: %+v", tc.name, got)
		}
		if tc.unit != "" && got.Basis != "explicit_unit" || tc.unit == "" && got.Basis != "field_name" {
			t.Errorf("basis: %+v", got)
		}
	}
}
func TestSemanticFieldUnknowns(t *testing.T) {
	for _, name := range []string{"", "x", "y", "Longitud", "area", "sup", "co", "power_mW", "energy_mWh", "data", "Idescat", "nombre", "m", "pressure_xx", "some_price_per_kg", "population_percent_2018", "no2_mg_m", "tur_1_con_menor_5_000_kwh_anno_t_fijo", "created_user", "m_s_informaci", "pm10_future", "temperature_kwh", "Temp", "fechafoo", "identity", "2024"} {
		got := fieldSemantic(name, "numeric")
		if got.ID != "unknown" || got.Basis != "unclassified" || got.Role != "unknown" || got.Unit != "" || got.Field != name {
			t.Errorf("%q: %+v", name, got)
		}
	}
}

func TestSemanticFieldsSavedIndex(t *testing.T) {
	root := os.Getenv("CIVIC_EXPANSION_AUDIT")
	if root == "" {
		t.Skip("set CIVIC_EXPANSION_AUDIT to a local public portal expansion audit")
	}
	store := filepath.Join(root, "store")
	files, err := filepath.Glob(filepath.Join(store, "portal-catalogs", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one catalog in the audit: %v", err)
	}
	index, err := portalcatalog.ReadIndex(store, strings.TrimSuffix(filepath.Base(files[0]), ".json"))
	if err != nil {
		t.Fatal(err)
	}
	var fields, units, profiles, described, measured, unitSets int
	roles := map[string]int{}
	ids := map[string]int{}
	for _, d := range index.Entries {
		if d.Profile == nil {
			continue
		}
		profiles++
		hasHint, hasMeasure, hasUnit := false, false, false
		for _, c := range d.Profile.Columns {
			m := fieldSemantic(c.Name, c.DeclaredType)
			fields++
			roles[m.Role]++
			if m.Field != c.Name || m.ID == "" || m.Label == "" || m.Grain != "" || m.Method != "" || m.Quality != "" || m.Universe != "" {
				t.Fatalf("lossy or over-specified annotation: %+v", m)
			}
			if m.Role != "unknown" {
				hasHint = true
			}
			if m.Role == "measurement" {
				hasMeasure = true
				ids[m.ID]++
			}
			if m.Unit != "" {
				if m.Basis != "explicit_unit" || m.Role != "measurement" {
					t.Fatal(m)
				}
				units++
				hasUnit = true
			}
		}
		if hasHint {
			described++
		}
		if hasMeasure {
			measured++
		}
		if hasUnit {
			unitSets++
		}
	}
	if fields != index.Stats.Columns || profiles != index.Stats.Profiles || units == 0 || roles["unknown"] == 0 || roles["identifier"] == 0 {
		t.Fatal(fields, profiles, roles, units)
	}
	t.Logf("datasets=%d profiles=%d described=%d measured=%d with_units=%d fields=%d units=%d distinct_measurements=%d roles=%v measures=%v", len(index.Entries), profiles, described, measured, unitSets, fields, units, len(ids), roles, ids)
}
