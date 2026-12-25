package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func TestCompareSourceAndReceipt(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	if err := fixture.Write(dir, fixture.Rows); err != nil {
		t.Fatal(err)
	}
	importer := func(name, body string, adapter snapshot.Adapter) string {
		file, pins := filepath.Join(dir, name), filepath.Join(dir, "inputs.json")
		if body != "" {
			p := snapshot.Pin{File: name, Synthetic: true, SHA256: snapshot.Hash([]byte(body))}
			b, _ := json.Marshal(map[string]any{"access_date": "2026-02-01", "inputs": []snapshot.Pin{p}})
			if err := os.WriteFile(file, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(pins, b, 0600); err != nil {
				t.Fatal(err)
			}
		}
		s, err := snapshot.Import(root, pins, file, "2026-01", adapter)
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	q := CompareRequest{
		Lat: 41.387, Lon: 2.17, CRS: "EPSG:4326", Radius: 500, Timezone: "Europe/Madrid", Grain: "hour",
		Station: "X4", MonitorID: "A",
		First:  Period{Start: "2026-01-02T00:00:00+01:00", End: "2026-01-02T03:00:00+01:00", Precipitation: "wet"},
		Second: Period{Start: "2026-01-02T00:00:00+01:00", End: "2026-01-02T03:00:00+01:00", Precipitation: "dry"},
	}
	q.NoiseID = importer(fixture.Stem+".zip", "", noise.EnergyProfile)
	old := importer(fixture.Stem+".zip", "", noise.LevelProfile)
	q.EquipmentID = importer(equipment.Filename, equipment.Header+"\nA,1,C,Test,1,1,Test,1,Test,41.387,2.17,2025-01-01,,TEST\n", equipment.Adapter)
	q.WeatherID = importer("2026"+weather.DailySuffix, "DATA_LECTURA,DATA_EXTREM,CODI_ESTACIO,ACRÒNIM,VALOR\n2026-01-02,NA,X4,PPT,0\n", weather.DailyAdapter)
	_, err := ComparePeriods(root, q)
	code(t, err, "unsupported_edition")
	q.WeatherID = importer("xema-2026-01.json", `[
 {"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-01-01T23:00:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"0"},
 {"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-01-01T23:30:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"0"}
 ]`, weather.Adapter)
	alt := q
	alt.Station = weather.PortStation
	_, err = ComparePeriods(root, alt)
	code(t, err, "incompatible_snapshots")
	alt = q
	alt.NoiseID = old
	_, err = ComparePeriods(root, alt)
	code(t, err, "unsupported_edition")
	alt = q
	alt.MonitorID = "other"
	_, err = ComparePeriods(root, alt)
	code(t, err, "invalid_request")
	c, err := ComparePeriods(root, q)
	if err != nil || c.First.Selected != 0 || c.Second.Selected != 1 || c.Second.Unknown != 2 || c.Second.LAeq != nil || c.Difference.LAeq != nil {
		t.Fatal(c, err)
	}
	id := c.EvidenceID
	r, err := GetEvidence(root, Lookup{id})
	if err != nil || r.Comparison == nil || r.Comparison.EvidenceID != id || len(r.Additional) != 2 {
		t.Fatal(r, err)
	}

	checkSpatialReceipt(t, root, r)
	for _, bad := range []string{"cmp1.invalid", id[:len(id)-64] + strings.Repeat("0", 64)} {
		_, err = GetEvidence(root, Lookup{bad})
		code(t, err, "evidence_unavailable")
	}
	file := filepath.Join(root, q.WeatherID, "source.json")
	if err = os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = GetEvidence(root, Lookup{id})
	code(t, err, "digest_mismatch")
}
