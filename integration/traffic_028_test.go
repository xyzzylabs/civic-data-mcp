package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CIVIC_TRAFFIC_HISTORY points to a May–December 2024 traffic store parent.
// Expected counts come from independent current-only source audits. Read the
// requests from the operator's adjacent monthly import list. No raw file or
// private store is required for the default synthetic suite.
func TestBarcelonaTrafficHistoryStdio(t *testing.T) {
	store := os.Getenv("CIVIC_TRAFFIC_HISTORY")
	if store == "" {
		t.Skip("requires May–December 2024 traffic imports")
	}
	b, err := os.ReadFile(filepath.Join(store, "requests.json"))
	check(t, err)
	var requests []object
	check(t, json.Unmarshal(b, &requests))
	expected := map[string][2]int{
		"2024-05 TRAMS": {742, 1256046}, "2024-05 ITINERARIS": {741, 175110},
		"2024-06 TRAMS": {709, 1185285}, "2024-06 ITINERARIS": {709, 166378},
		"2024-07 TRAMS": {744, 1202023}, "2024-07 ITINERARIS": {744, 164948},
		"2024-08 TRAMS": {663, 1041174}, "2024-08 ITINERARIS": {663, 144340},
		"2024-09 TRAMS": {713, 1172431}, "2024-09 ITINERARIS": {713, 157510},
		"2024-10 TRAMS": {738, 1208036}, "2024-10 ITINERARIS": {739, 164166},
		"2024-11 TRAMS": {720, 1127023}, "2024-11 ITINERARIS": {720, 150430},
		"2024-12 TRAMS": {736, 1067049}, "2024-12 ITINERARIS": {736, 149501},
	}
	if len(requests) != len(expected) {
		t.Fatalf("expected 16 requests, got %d", len(requests))
	}
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		for _, q := range requests {
			r := call("read_traffic", q)
			key := r["month"].(string) + " " + r["source"].(string)
			ref, ok := expected[key]
			if !ok || r["current_hours"] != float64(ref[0]) || r["summary"].(object)["current_rows"] != float64(ref[1]) {
				t.Fatalf("unexpected or repeated result %s: %v", key, r["summary"])
			}
			delete(expected, key)
			if key == "2024-06 ITINERARIS" && !strings.HasSuffix(r["evidence"].(object)["transform"].(string), "+exact-prefix-v1") {
				t.Fatal("missing byte-level correction in June evidence")
			}
			if r["month"] == "2024-10" {
				q["offset"], q["limit"] = 624, 8
				fold := call("read_traffic", q)
				want := 468.0
				if r["source"] == "TRAMS" {
					want = 2660
				}
				if fold["excluded_clock_rows"] != want || fold["expected_hours"] != 745.0 {
					t.Fatal("bad clock totals")
				}
				ambiguous := 0
				for _, v := range fold["gaps"].([]any) {
					gap := v.(object)
					if gap["reason"] == "ambiguous_local_hour" {
						ambiguous++
						if gap["start"] != "2024-10-27T02:00:00+02:00" || gap["end_exclusive"] != "2024-10-27T03:00:00+01:00" {
							t.Fatal(gap)
						}
					}
				}
				if ambiguous != 1 {
					t.Fatal("missing or duplicate October fold")
				}
			} else if r["excluded_clock_rows"] != 0.0 {
				t.Fatal("unexpected clock exclusion outside October")
			}
			t.Log(key, r["current_hours"], r["evidence"].(object)["output_sha256"])
		}
	})
}
