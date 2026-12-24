package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// TestBicingReference uses a separate reference file only in the test client.
func TestBicingReference(t *testing.T) {
	path := os.Getenv("CIVIC_BICING_REFERENCE")
	if path == "" {
		t.Skip("set CIVIC_BICING_REFERENCE for the private Bicing check")
	}
	data, err := os.ReadFile(path)
	check(t, err)
	var ref object
	check(t, json.Unmarshal(data, &ref))
	bin := binaries(t)
	store, status, info := os.Getenv("CIVIC_BICING_STORE"), os.Getenv("CIVIC_STATUS_ID"), os.Getenv("CIVIC_INFO_ID")
	if store == "" && status == "" && info == "" {
		store = t.TempDir()
		prepare := func(key string) string {
			return cli(t, bin, store, nil, "import", "-archive", os.Getenv(key), "-month", "2025-04", "-manifest", os.Getenv("CIVIC_MANIFEST"))["snapshot_id"].(string)
		}
		status = prepare("CIVIC_STATUS")
		info = prepare("CIVIC_INFO")
	}
	if store == "" || status == "" || info == "" {
		t.Fatal("need both prepared snapshot IDs and their store")
	}
	start, err := time.Parse(time.RFC3339, "2025-04-01T00:00:00+02:00")
	check(t, err)
	end := start.AddDate(0, 1, 0)
	query := object{"snapshot_id": status, "timezone": "Europe/Madrid", "grain": "hour", "start": start.Format(time.RFC3339), "end": end.Format(time.RFC3339)}
	var coverage, history object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		coverage = call("get_coverage", query)
		for _, item := range []struct {
			got object
			key string
		}{{coverage, "bicing_snapshots"}, {coverage["fresh"].(object), "bicing_service_lag_0_900s"}} {
			expected := ref[item.key].(object)
			for field, k := range map[string]string{"rows": "Rows", "reporting_ids": "IDs", "occupied_hours": "Hours", "occupied_id_hours": "IDHours"} {
				if item.got[field] != expected[k] || expected[k] == nil {
					t.Errorf("%s %s: %v, want %v", item.key, field, item.got[field], expected[k])
				}
			}
			if item.got["possible_id_hours"] != ref["bicing_snapshots"].(object)["IDs"].(float64)*end.Sub(start).Hours() {
				t.Fatal("wrong ceiling")
			}
		}
		skipped := coverage["import_excluded"].(object)
		if skipped["unkeyed"] != ref["bicing_unkeyed_rows"] || skipped["outside_month"] != ref["bicing_outside_month"] {
			t.Fatal(skipped)
		}
		history = call("get_station_history", object{"snapshot_id": info, "status_snapshot_id": status})
		source := call("get_evidence", object{"evidence_id": history["evidence_id"]})["source"].(object)
		key := filepath.Base(source["input"].(object)["file"].(string))
		if history["matched_ids"] != ref[key+"_matched_ids"] || history["moved_over_25m"] != ref[key+"_moved_over_25m"] {
			t.Fatal("independent station comparison failed")
		}
		if history["stable_ids"] != history["matched_ids"].(float64)-history["moved_over_25m"].(float64) {
			t.Fatal("moved IDs retained")
		}
		for _, q := range []struct{ language, term, id string }{
			{"en", "bike availability", status}, {"es", "disponibilidad de bicicletas", status}, {"ca", "disponibilitat de bicicletes", status},
			{"en", "station locations", info}, {"es", "ubicación de estaciones", info}, {"ca", "ubicació de les estacions", info},
		} {
			found := call("search_datasets", object{"query": q.term, "language": q.language, "month": "2025-04"})
			if found["total"] != 1.0 {
				t.Fatal(found)
			}
			editions := found["matches"].([]any)[0].(object)["editions"].([]any)
			match := false
			for _, e := range editions {
				if e.(object)["snapshot_id"] == q.id {
					match = true
				}
			}
			if !match {
				t.Fatalf("missing pinned edition for %s", q.term)
			}
		}
	})
	compareStdio(t, bin, store, func(call func(string, object) object) {
		for key, want := range map[string]object{"result": coverage, "history": history} {
			r := call("get_evidence", object{"evidence_id": want["evidence_id"]})
			if !reflect.DeepEqual(r[key], want) {
				t.Fatalf("changed %s after restart", key)
			}
		}
	})
	t.Logf("raw %v, fresh %v, matched %v, moved %v", coverage["rows"], coverage["fresh"].(object)["rows"], history["matched_ids"], history["moved_over_25m"])
}
