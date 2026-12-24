package integration_test

import (
	"os"
	"testing"
)

// TestXEMAReferenceStdio uses the April XEMA capture alongside the same
// four municipal snapshots as TestSpatialReferenceStdio. Both windows
// start at 10:00 UTC. Source flags determine whether zero is observed.
func TestXEMAReferenceStdio(t *testing.T) {
	id := os.Getenv("CIVIC_XEMA_ID")
	if id == "" {
		t.Skip("set CIVIC_XEMA_ID to enable the private XEMA reference check")
	}
	for _, key := range []string{"CIVIC_STORE", "CIVIC_LEVEL_ID", "CIVIC_EQUIPMENT_ID", "CIVIC_STATUS_ID", "CIVIC_INFO_ID"} {
		if os.Getenv(key) == "" {
			t.Fatalf("missing %s for the private XEMA check", key)
		}
	}
	const rawSHA = "dff5f5a3356b0de5c9a5ae7dd58a70a3607c0457e7102034ac99735a8d0a2bd6"
	bin, store := binaries(t), os.Getenv("CIVIC_STORE")
	q := object{
		"noise_snapshot_id": os.Getenv("CIVIC_LEVEL_ID"), "equipment_snapshot_id": os.Getenv("CIVIC_EQUIPMENT_ID"),
		"status_snapshot_id": os.Getenv("CIVIC_STATUS_ID"), "info_snapshot_id": os.Getenv("CIVIC_INFO_ID"),
		"weather_snapshot_id": id, "weather_station": "X4",
		"lat": 41.387, "lon": 2.17, "radius_m": 500, "crs": "EPSG:4326",
		"timezone": "Europe/Madrid", "grain": "hour", "location_policy": "observed",
	}
	var validated object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		coverage := call("get_weather_coverage", object{"snapshot_id": id, "start": "2025-04-01T00:00:00+02:00", "end": "2025-05-01T00:00:00+02:00", "timezone": "Europe/Madrid", "grain": "hour"})
		if len(coverage["stations"].([]any)) != 3 {
			t.Fatal(coverage)
		}
		for _, raw := range coverage["stations"].([]any) {
			sta := raw.(object)
			if sta["complete_hours"] != 48.0 || sta["incomplete_hours"] != 672.0 || sta["positive_precipitation_hours"] != 0.0 || sta["zero_precipitation_hours"] != 48.0 || sta["precipitation_slots"].(object)["valid"] != 96.0 {
				t.Fatal(sta)
			}
		}
		for _, tc := range []struct {
			date, flag        string
			temperature, rain any
			fresh, bikes      float64
		}{
			// On April 1 even the reported zero rain lacks a validation flag.
			{"2025-04-01", "missing_flag", nil, nil, 15, 209},
			// On April 28 the two V-flagged temperatures were 20.7 and 20.9.
			{"2025-04-28", "valid", 20.8, 0.0, 16, 167},
		} {
			q["start"], q["end"] = tc.date+"T12:00:00+02:00", tc.date+"T13:00:00+02:00"
			result := call("query_spatial", q)
			h := spatialHour(t, result)
			if h["start"] != q["start"] || h["both_reporting"] != true || result["daily_context"] != nil {
				t.Fatalf("%s: wrong join window or layers: %v", tc.date, h)
			}
			n, b, w := h["noise"].(object), h["bicing"].(object), h["weather"].(object)
			if n["levels"].(object)["rows"] != 60.0 || b["fresh_ids"] != tc.fresh || b["bikes"] != tc.bikes {
				t.Fatalf("%s: weather changed municipal observations: %v", tc.date, h)
			}
			for field, want := range map[string]any{"temperature_c": tc.temperature, "precipitation_mm": tc.rain} {
				if got, ok := w[field]; !ok || got != want {
					t.Fatalf("%s: %s = %v (present %t), want %v", tc.date, field, got, ok, want)
				}
			}
			for _, key := range []string{"temperature_coverage", "precipitation_coverage"} {
				if w[key].(object)[tc.flag] != 2.0 {
					t.Fatalf("%s: expected two %s slots in %s: %v", tc.date, tc.flag, key, w)
				}
			}
			if tc.flag == "valid" {
				validated = result
			}
		}
		receipt := call("get_evidence", object{"evidence_id": validated["evidence_id"]})
		for _, source := range receipt["additional_sources"].([]any) {
			s := source.(object)
			if s["snapshot_id"] == id {
				m := s["source"].(object)
				if m["dataset_id"] != "nzvn-apee" || m["input"].(object)["sha256"] != rawSHA {
					t.Fatalf("unexpected XEMA source: %v", m)
				}
				excluded := m["excluded"].(object)
				counts := m["counts"].(object)
				if excluded["missing_flag"] != 7666.0 || excluded["rejected_flag"] != 1.0 || counts["rows"] != 576.0 || counts["invalid_value"] != 0.0 {
					t.Fatalf("unexpected weather validation accounting: %v %v", excluded, counts)
				}
				return
			}
		}
		t.Fatal("missing XEMA source in the spatial receipt")
	})
	verifySpatialReceipt(t, bin, store, validated)
}
