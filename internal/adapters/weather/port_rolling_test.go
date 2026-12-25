package weather

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestPortRolling(t *testing.T) {
	start, _, _ := snapshot.Month("2027-01", PortAdapter.Zone)
	pin := snapshot.Pin{File: PortRollingFile, URL: portDataset + "/resource/" + portRollingID + "/download/" + PortRollingFile, Catalogue: portDescription + portRollingID}
	if m, err := describePort(pin, start); err != nil || m.Parser != "dispensari-three-day-csv/v1" {
		t.Fatal(err)
	}
	pin.URL = strings.Replace(pin.URL, portRollingID, "00000000-0000-0000-0000-000000000001", 1)
	pin.Catalogue = ""
	if _, err := describePort(pin, start); err == nil {
		t.Fatal("accepted different resource")
	}
	load := func(rows []string) (*PortIndex, error) {
		i, _, err := loadSynthetic(t, "2027-01", PortRollingFile, portHeader+"\n"+strings.Join(rows, "\n")+"\n", PortAdapter, DecodePort)
		return i, err
	}
	rows := portHour(start, "11.5", "0")
	i, err := load(rows)
	if err != nil || i.At(start).TemperatureC == nil || *i.At(start).TemperatureC != 11.5 {
		t.Fatal(err)
	}
	if _, err := load(append(rows, portRow(start.Add(73*time.Hour), "1", "2"))); err == nil {
		t.Fatal("unexpected rolling time span")
	}
}
func TestPortRollingReal(t *testing.T) {
	dir := os.Getenv("CIVIC_COLLECT_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_COLLECT_AUDIT to the verified offline export")
	}
	dir = filepath.Join(dir, "context")
	root := t.TempDir()
	e, err := snapshot.Import(root, filepath.Join(dir, "port-pins.json"), filepath.Join(dir, PortRollingFile), "2026-12", PortAdapter)
	if err != nil {
		t.Fatal(err)
	}
	m, b, err := snapshot.LoadIndex(root, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	i, err := DecodePort(m, b)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC)
	h := i.At(start)
	if h.TemperatureC == nil || *h.TemperatureC != 70490.0/6000 || h.PrecipitationMM == nil || *h.PrecipitationMM != 0 || h.PrecipitationCoverage.UsableUnflagged != 6 {
		t.Fatal(h)
	}
	if next := i.At(start.Add(time.Hour)); next.PrecipitationMM != nil || next.TemperatureC != nil || next.TemperatureCoverage.Absent != 5 {
		t.Fatal(next)
	}
	t.Log(e.ID, *h.TemperatureC, *h.PrecipitationMM)
}
