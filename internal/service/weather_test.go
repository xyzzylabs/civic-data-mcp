package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/weather"
)

func TestWeatherCoverageReceipt(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`[
 {"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-10-25T00:00:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"0"},
 {"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-10-25T00:30:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"0"},
 {"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-10-25T01:00:00.000","codi_base":"SH","valor_lectura":"1"}
 ]`)
	name := "xema-2026-10.json"
	pin := snapshot.Pin{File: name, Synthetic: true, SHA256: snapshot.Hash(body)}
	raw, _ := json.Marshal(map[string]any{"access_date": "2026-12-01", "inputs": []snapshot.Pin{pin}})
	pins, archive := filepath.Join(dir, "pins.json"), filepath.Join(dir, name)
	for file, b := range map[string][]byte{pins: raw, archive: body} {
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := snapshot.Import(dir, pins, archive, "2026-10", weather.Adapter)
	if err != nil {
		t.Fatal(err)
	}
	q := Request{s.ID, "2026-10-25T02:00:00+02:00", "2026-10-25T03:00:00+01:00", "Europe/Madrid", "hour"}
	v, err := GetWeatherCoverage(dir, q)
	if err != nil || v.Hours != 2 || len(v.Stations) != 3 {
		t.Fatal(v, err)
	}
	x4 := v.Stations[1]
	if x4.Dry != 1 || x4.Wet != 0 || x4.Complete != 0 || x4.Precipitation != 1 || x4.PrecipitationSlots.MissingFlag != 1 || x4.PrecipitationSlots.Absent != 1 || v.Stations[0].TemperatureSlots.Absent != 4 {
		t.Fatal(v)
	}
	r, err := GetEvidence(dir, Lookup{v.EvidenceID})
	if err != nil || !reflect.DeepEqual(r.WeatherCoverage, &v) {
		t.Fatal(r, err)
	}
	for _, bad := range []string{"wx1.bad", v.EvidenceID + "0", strings.Replace(v.EvidenceID, "wx1.", "ev1.", 1)} {
		if _, err := GetEvidence(dir, Lookup{bad}); err == nil {
			t.Fatal("accepted altered evidence")
		}
	}
	_, err = GetCoverage(dir, q)
	code(t, err, "unsupported_edition")
	var l layers
	err = l.load(dir, SpatialRequest{WeatherID: s.ID, Station: weather.PortStation, Timezone: q.Timezone}, "2026-10")
	code(t, err, "incompatible_snapshots")
	q.Start = "2026-10-25T02:00:00+01:00"
	second, err := GetWeatherCoverage(dir, q)
	if err != nil || second.Hours != 1 || second.Stations[1].Dry != 0 || second.EvidenceID == v.EvidenceID {
		t.Fatal(second, err)
	}
	path := filepath.Join(dir, s.ID, "source.json")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(body, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = GetEvidence(dir, Lookup{v.EvidenceID})
	code(t, err, "digest_mismatch")
}
