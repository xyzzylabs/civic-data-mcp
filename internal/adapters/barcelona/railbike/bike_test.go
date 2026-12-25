package railbike

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func fixture() capture {
	return capture{
		Info: []byte(`{"version":"3.0","last_updated":"2026-12-23T20:01:00Z","data":{"stations":[{"station_id":"01","lat":41.38,"lon":2.1},{"station_id":"1","lat":41.38,"lon":2.1},{"station_id":"2","lat":41.38,"lon":2.1},{"station_id":"3","lat":41.38,"lon":2.1},{"station_id":"4","lat":41.38,"lon":2.1},{"station_id":"5","lat":41.7,"lon":2.6}]}}`),
		Status: []byte(`{"version":"3.0","last_updated":"2026-12-23T20:01:01Z","data":{"stations":[
 {"station_id":"01","num_vehicles_available":0,"num_docks_available":10,"last_reported":"2026-12-23T20:00:00Z","is_installed":true,"is_renting":true,"is_returning":true},
 {"station_id":"1","num_vehicles_available":5,"num_docks_available":0,"last_reported":"2026-12-23T19:59:59.999Z","is_installed":true,"is_renting":true,"is_returning":true},
 {"station_id":"2","num_vehicles_available":2,"num_docks_available":9,"last_reported":"2026-12-23T20:00:00Z","is_installed":true,"is_renting":false,"is_returning":true},
 {"station_id":"3","num_vehicles_available":7,"num_docks_available":1,"last_reported":"2026-12-23T20:15:00.001Z","is_installed":true,"is_renting":true,"is_returning":true},
 {"station_id":"missing"}
 ]}}`),
	}
}
func TestGBFSAsOf(t *testing.T) {
	idx, err := parse(fixture(), "test")
	if err != nil || idx.Receipt.Unlocated != 1 {
		t.Fatal(err)
	}
	at, _ := time.Parse(time.RFC3339, "2026-12-23T20:15:00Z")
	got, err := idx.Near(41.38, 2.1, 100, at)
	if err != nil || got != (Nearby{Published: true, Within: 5, Stations: 1, Bikes: 0, Docks: 10, Missing: 1, Future: 1, Stale: 1, Offline: 1}) {
		t.Fatal(got, err)
	}
	if before, err := idx.Near(41.38, 2.1, 100, at.Add(-14*time.Minute)); err != nil || before != (Nearby{}) {
		t.Fatal(before, err)
	}
	if _, err := idx.Near(41.38, 2.1, 0, at); err == nil {
		t.Fatal("zero radius")
	}
	if _, err := idx.Near(-100, 2.1, 100, at); err == nil {
		t.Fatal("invalid point")
	}
}
func TestGBFSStrict(t *testing.T) {
	for _, bad := range [][2]string{{"3.0", "2.0"}, {"T20:01", "T19:35"}, {`"station_id":"1"`, `"station_id":"01"`}, {`"lat":41.38`, `"lat":123`}, {`"version"`, `"version":"3.0","version"`}} {
		c := fixture()
		c.Info = []byte(strings.Replace(string(c.Info), bad[0], bad[1], 1))
		if _, err := parse(c, "test"); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	c := fixture()
	c.Status = []byte(strings.Replace(string(c.Status), `"num_docks_available":10`, `"num_docks_available":-1`, 1))
	if _, err := parse(c, "test"); err == nil {
		t.Fatal("negative stocks")
	}
}
func TestGBFSImmutable(t *testing.T) {
	root := t.TempDir()
	c := fixture()
	info, status := filepath.Join(root, "i"), filepath.Join(root, "s")
	if os.WriteFile(info, c.Info, 0600) != nil || os.WriteFile(status, c.Status, 0600) != nil {
		t.Fatal("cannot create fixtures")
	}
	i, s := snapshot.Hash(c.Info), snapshot.Hash(c.Status)
	if _, err := Import(root, info, status, s, i); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	r, err := Import(root, info, status, i, s)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := Import(root, info, status, i, s); err != nil || again != r {
		t.Fatal(again, err)
	}
	if _, err := Load(root, "../evil"); err == nil {
		t.Fatal("invalid ID")
	}
	path := filepath.Join(root, folder, r.ID+".json")
	if os.Chmod(path, 0600) != nil || os.WriteFile(path, []byte("{}"), 0600) != nil {
		t.Fatal("cannot modify fixture")
	}
	if _, err := Load(root, r.ID); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
	if _, err := Import(root, info, status, i, s); err == nil {
		t.Fatal("failed to notice corrupted destination")
	}
}

func TestGBFSReal(t *testing.T) {
	dir := os.Getenv("CIVIC_COLLECT_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_COLLECT_AUDIT to the verified offline export")
	}
	dir = filepath.Join(dir, "context")
	root := t.TempDir()
	receipt, err := Import(root, filepath.Join(dir, "station_information.json"), filepath.Join(dir, "station_status.json"), "81233115a741590c1c63ecca680409573e91a125aa22cc18fcb544a7d417e83c", "8eab3cf188e0494166fae6c7984161730926b069879fa4ec77b3eeed77a8d103")
	if err != nil || receipt.Stations != 548 || receipt.Statuses != 548 || receipt.Unlocated != 0 {
		t.Fatal(receipt, err)
	}
	idx, err := Load(root, receipt.ID)
	if err != nil {
		t.Fatal(err)
	}
	at, _ := time.Parse(time.RFC3339, "2026-12-23T20:17:00Z")
	got, err := idx.Near(41.38563194, 2.168720219, 500, at)
	// Independent haversine result at FGC stop PC using the stored raw JSON.
	if err != nil || got != (Nearby{Published: true, Within: 17, Stations: 16, Bikes: 154, Docks: 212, Stale: 1}) {
		t.Fatal(got, err)
	}
	t.Log(receipt.ID, got)
}
