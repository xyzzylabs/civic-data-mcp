package replay

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Optional private reference replay. An operator supplies the previous
// offline audits and a separate monthly store. All writes use fresh roots.
func TestReplayReference(t *testing.T) {
	base := os.Getenv("CIVIC_REPLAY_AUDIT")
	layers := os.Getenv("CIVIC_STORE")
	if base == "" || layers == "" {
		t.Skip("set CIVIC_REPLAY_AUDIT and CIVIC_STORE to the verified offline references")
	}
	for _, v := range []struct{ tool, series, query string }{
		{"join_portals", "bulk-joins", "requests/mixed.json"},
		{"join_portals", "bulk-joins", "requests/live.json"},
		{"export_join", "bulk-joins", "requests/district.json"},
		{"join_portals", "expanded-coverage", "join.json"},
		{"plan_portal_join", "expanded-coverage", "plan.json"},
		{"get_portal_history", "historical-coverage", "history.json"},
		{"join_portals", "historical-coverage", "join.json"},
		{"plan_idescat_join", "idescat-coverage", "plan.json"},
		{"join_portals", "idescat-coverage", "geometry.json"},
		{"join_sources", "joins-audit", "requests/joint-2025.json"},
		{"compare_periods", "compare-april-2025", "comparison.json"},
		{"match_gtfs_rt", "gtfs-rail", `{"schedule_id":"25bcfb7ce0a61d2498fb1496c2631f6a4bd512a11917b41ab31adbdeaa0042ca","capture_id":"61e24b7bb19af938ba376053d13e0e9a897e6d9abb41bcc46c8359642a5b929c"}`},
		{"gtfs_route_reliability", "gtfs-rail", `{"schedule_id":"25bcfb7ce0a61d2498fb1496c2631f6a4bd512a11917b41ab31adbdeaa0042ca"}`},
		{"get_gtfs_history", "gtfs-rail", `{"source":"fgc","kind":"trip_updates","limit":2,"distinct":true}`},
		{"join_gtfs_context", "gtfs-rail", `{"schedule_id":"25bcfb7ce0a61d2498fb1496c2631f6a4bd512a11917b41ab31adbdeaa0042ca","mode":"station","stop_id":"PC","start":"2025-04-28T12:00:00+02:00","end":"2025-04-28T13:00:00+02:00","radius_m":500,"noise_snapshot_id":"a3b9d150c727e6149e17095151f10f21bc500cdc04206e89f29db2f40d063b5c","equipment_snapshot_id":"9aa9e45621d51ea4047b5adb8cad0e1db169c520ebe69a688862328155b36e9b","status_snapshot_id":"343225091d91849c14784b1f556e81d19e148a448fb5da574e15771df8777a49","info_snapshot_id":"8918c9c2b02bdb72c15192ceb7e06c761bb8aad295434f0e253921430e712a8f"}`},
	} {
		t.Run(v.tool+"/"+v.series, func(t *testing.T) {
			root := filepath.Join(base, v.series, "store")
			if v.tool == "join_sources" || v.tool == "compare_periods" {
				root = layers
			}
			b := []byte(v.query)
			if !json.Valid(b) {
				var err error
				b, err = os.ReadFile(filepath.Join(base, v.series, v.query))
				if err != nil {
					t.Fatal(err)
				}
			}
			dir := t.TempDir()
			zip := filepath.Join(dir, "replay.zip")
			got, err := Export(root, layers, v.tool, b, zip)
			if err != nil {
				t.Fatal(err)
			}
			check, err := Restore(filepath.Join(dir, "new"), zip, got.ArchiveSHA256)
			if err != nil || check != got {
				t.Fatal(check, got, err)
			}
			t.Logf("%d dependencies, response %s", got.Dependencies, got.ResponseSHA256)
		})
	}
}
