package portals

import (
	"encoding/json"
	"testing"
)

func TestHistoryGeometryFallback(t *testing.T) {
	for _, tc := range []struct {
		lat  string
		pos  []any
		want bool
	}{
		{"4112345", []any{json.Number("2.12"), json.Number("41.12")}, true},
		{"41.12345", []any{2.12, 41.12}, false},
		{"4112345", []any{41.12, 2.12}, false},
		{"4112345", []any{0, 0}, false},
		{"4112345", nil, false},
	} {
		row := map[string]any{"latitud": tc.lat, "longitud": "2.12", "geocoded_column": map[string]any{"type": "Point", "coordinates": tc.pos}}
		if recoverAirPoint(row) != tc.want || row["geocoded_column"] != nil {
			t.Fatal(row)
		}
		if tc.want && row["latitud"] != tc.pos[1] || !tc.want && row["latitud"] != tc.lat {
			t.Fatal(row)
		}
	}
}
func TestHistoryLegacyCoordinates(t *testing.T) {
	row := map[string]any{"Coordenades": "(41.123, 2.45)", "DataIncidencia": "2021-06-15"}
	if normalizeCleaning(row) != nil || row["Latitud"] != "41.123" || row["Longitud"] != "2.45" || row["Coordenades"] != nil || row["DataIncidencia"] != "2021-06-15" {
		t.Fatal(row)
	}
	if normalizeCleaning(map[string]any{"Coordenades": "(1,2,3)"}) == nil {
		t.Fatal("invalid axes accepted")
	}
}
