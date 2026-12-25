package weatherquery

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestReceiptWindowAndNamespace(t *testing.T) {
	root := t.TempDir()
	body := []byte(`[
 {"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-10-31T22:00:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"2"}
 ]`)
	pin := snapshot.Pin{File: "xema-2026-10.json", Synthetic: true, SHA256: snapshot.Hash(body)}
	archive := filepath.Join(root, pin.File)
	if err := os.WriteFile(archive, body, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := snapshot.ImportPinned(root, archive, "2026-10", weather.Adapter, pin, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	// The last hour in this autumn month ends at elapsed hour 745.
	q := Request{SnapshotID: s.ID, Start: "2026-10-31T23:00:00+01:00", End: "2026-11-01T00:00:00+01:00", Timezone: "Europe/Madrid", Grain: "hour"}
	v, err := GetWeatherCoverage(root, q)
	if err != nil || !strings.Contains(v.EvidenceID, ".744.745.") || v.Hours != 1 || v.Request != q {
		t.Fatal(v, err)
	}
	if len(v.Stations) != 3 || v.Stations[1].PrecipitationSlots.Valid != 1 || v.Stations[1].Wet != 0 || v.Stations[1].Dry != 0 {
		t.Fatal("one half-hour cannot establish an hourly total", v.Stations)
	}
	r, err := GetEvidence(root, Lookup{EvidenceID: v.EvidenceID})
	if err != nil || !reflect.DeepEqual(r.WeatherCoverage, &v) || r.Source.Input.SHA256 != pin.SHA256 {
		t.Fatal(r, err)
	}
	for _, bad := range []string{
		strings.Replace(v.EvidenceID, "wx1.", "ev1.", 1),
		strings.Replace(v.EvidenceID, ".744.", ".743.", 1),
		strings.Replace(v.EvidenceID, ".745.", ".744.", 1),
		strings.Replace(v.EvidenceID, ".745.", ".746.", 1),
		strings.Replace(v.EvidenceID, r.ResultSHA256, strings.Repeat("0", 64), 1),
	} {
		var e *snapshot.Error
		if _, err := GetEvidence(root, Lookup{EvidenceID: bad}); !errors.As(err, &e) || e.Code != "evidence_unavailable" {
			t.Errorf("unexpected result for %q: %v", bad, err)
		}
	}
}
