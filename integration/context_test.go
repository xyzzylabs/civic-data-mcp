package integration_test

import (
	"math"
	"os"
	"testing"
)

// Optional verification against the immutable railway and measurement
// editions. The network is unnecessary and no timed polling is involved.
func TestRailContextOffline(t *testing.T) {
	root := os.Getenv("CIVIC_CONTEXT_STORE")
	if root == "" {
		t.Skip("set CIVIC_CONTEXT_STORE to the combined reference store")
	}
	const fgc = "25bcfb7ce0a61d2498fb1496c2631f6a4bd512a11917b41ab31adbdeaa0042ca"
	compareStdio(t, binaries(t), root, func(call func(string, object) object) {
		rel := call("gtfs_route_reliability", object{"schedule_id": fgc, "threshold_seconds": 300})
		summary := rel["summary"].(object)
		if summary["comparable_forecasts"] != 185.0 || summary["within_threshold"] != 182.0 || summary["observed_trips"] != 17.0 || summary["scheduled_trips"] != 2027.0 {
			t.Fatal(summary)
		}
		site := object{"mode": "station", "schedule_id": fgc, "stop_id": "PC", "start": "2025-04-28T12:00:00+02:00", "end": "2025-04-28T13:00:00+02:00", "radius_m": 500, "weather_radius_m": 1000, "weather_station": "X4"}
		for k, key := range map[string]string{"weather": "XEMA", "noise": "ENERGY", "equipment": "EQUIPMENT", "status": "STATUS", "info": "INFO"} {
			site[k+"_snapshot_id"] = os.Getenv("CIVIC_" + key + "_ID")
		}
		out := call("join_gtfs_context", site)
		r := out["rows"].([]any)[0].(object)
		h := r["hour"].(object)
		if r["anchor"].(object)["match_status"] != "site_only" || r["weather_scope"] != "station_in_radius" || h["weather"].(object)["temperature_c"] != 20.8 || h["bicing"].(object)["bikes"] != 184.0 || math.Abs(h["noise"].(object)["nearest_hourly_laeq_db"].(float64)-61.87492961) > 1e-6 {
			t.Fatal(r)
		}
		if os.Getenv("CIVIC_COLLECT_AUDIT") == "" {
			return
		}
		const bikes = "00f9393232480523b9c21be7cbff9c79d9bfcd5604ebce9db374086d15485270"
		pos := call("join_gtfs_context", object{"schedule_id": "7573bb6becc258d029e750588d91dc513ac9bce3e6954d78da75611aa51c4f05", "capture_id": "3bf5b367d333e814876d83af4c46fa8b57ad77e216ebb9e45da6c346423f2571", "mode": "position", "radius_m": 500, "start": "2026-12-23T20:00:00+01:00", "end": "2026-12-23T21:00:00+01:00", "bike_snapshot_id": bikes, "weather_station": "dispensari", "weather_snapshot_id": "6f0af39b1dcbc8d4771a3a051899aebcf9e0e10e45c1975d5ba40937dc11c515", "limit": 2})
		if pos["selection"].(object)["total"] != 33.0 {
			t.Fatal(pos["selection"])
		}
		for _, raw := range pos["rows"].([]any) {
			row := raw.(object)
			g := row["gbfs"].(object)
			w := row["hour"].(object)["weather"].(object)
			if g["published"] != false || g["bikes"] != nil || math.Abs(w["temperature_c"].(float64)-11.748333333) > 1e-6 || w["precipitation_mm"] != 0.0 {
				t.Fatal(row)
			}
		}
		pred := call("join_gtfs_context", object{"schedule_id": fgc, "capture_id": "1f8ae5d845dc852edf097992e049735ef00f2c4b26a12ce20269377ead33a04f", "mode": "forecast", "stop_id": "PC", "trip_id": "6c4bdae302747640fd55c10d40|6a2dc5e204", "radius_m": 500, "start": "2026-12-23T21:00:00+01:00", "end": "2026-12-23T22:00:00+01:00", "bike_snapshot_id": bikes})
		row := pred["rows"].([]any)[0].(object)
		g := row["gbfs"].(object)
		if row["anchor"].(object)["arrival_delta_seconds"] != 27.0 || g["published"] != true || g["fresh_operational"] != 16.0 || g["bikes"] != 154.0 || g["docks"] != 212.0 {
			t.Fatal(row)
		}
	})
}
