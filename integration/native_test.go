package integration_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func nativeReceipt(t *testing.T, call func(string, object) object, key string, snapshot, result object) {
	t.Helper()
	id, ok := result["evidence_id"].(string)
	if !ok || id == "" {
		t.Fatalf("missing %s evidence ID", key)
	}
	receipt := call("get_evidence", object{"evidence_id": id})
	if receipt["evidence_id"] != id || receipt["snapshot_id"] != snapshot["snapshot_id"] ||
		!reflect.DeepEqual(receipt["source"], snapshot["source"]) || !reflect.DeepEqual(receipt[key], result) {
		t.Fatalf("replayed %s or its source differs from the original", key)
	}
}

func TestNativeStdio(t *testing.T) {
	bin, store, dir := binaries(t), t.TempDir(), t.TempDir()
	const name = "2024_04_Abril_TRAMS_TRAMS.csv"
	const body = `idTram,data,estatActual,estatPrevist
10,20240401000500,0,1
100,20240401001000,0,2
10,20240401001500,3,5
21,20240402001000,6,6
`
	path, pins := filepath.Join(dir, name), filepath.Join(dir, "inputs.json")
	check(t, os.WriteFile(path, []byte(body), 0600))
	pin := object{"synthetic": true, "file": name, "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
	b, err := json.Marshal(object{"access_date": "2026-01-01", "inputs": []object{pin}})
	check(t, err)
	check(t, os.WriteFile(pins, b, 0600))
	s := cli(t, bin, store, nil, "import", "-archive", path, "-manifest", pins, "-month", "2024-04")
	check(t, os.Remove(path))
	id := s["snapshot_id"]
	var desc, first, page, grouped, missing object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		desc = call("describe_dataset", object{"snapshot_id": id})
		table := desc["table"].(object)
		if desc["snapshot_id"] != id || !reflect.DeepEqual(desc["source"], s["source"]) || !slices.Contains(desc["tools"].([]any), any("query_data")) ||
			table["kind"] != "traffic" || table["rows"] != 4.0 ||
			!reflect.DeepEqual(table["columns"], []any{"idTram", "data", "estatActual", "estatPrevist"}) ||
			!reflect.DeepEqual(table["empty_cells"], []any{0.0, 0.0, 0.0, 0.0}) {
			t.Fatalf("unexpected synthetic source description: %v", desc)
		}

		// A literal ID must not pick up its longer neighbour. Projection order
		// is explicit, even when the filter column is absent from the result.
		cols := []any{"estatActual", "data"}
		q := object{"snapshot_id": id, "filter_column": "idTram", "equals": "10", "columns": cols, "limit": 1}
		first = call("query_data", q)
		cursor, ok := first["next_cursor"].(string)
		if !ok || cursor == "" || first["matched_rows"] != 2.0 || first["total_rows"] != 4.0 ||
			!reflect.DeepEqual(first["columns"], cols) || !reflect.DeepEqual(first["rows"], []any{[]any{"0", "20240401000500"}}) {
			t.Fatalf("wrong first page: %v", first)
		}
		q["cursor"] = cursor
		page = call("query_data", q)
		if page["next_cursor"] != "" || page["matched_rows"] != 2.0 || page["evidence_id"] == first["evidence_id"] ||
			!reflect.DeepEqual(page["rows"], []any{[]any{"3", "20240401001500"}}) {
			t.Fatalf("wrong last page: %v", page)
		}

		grouped = call("query_data", object{"snapshot_id": id, "filter_column": "data", "equals": "20240401", "prefix": true, "group_by": "estatActual"})
		counts := map[string]float64{}
		for _, g := range grouped["groups"].([]any) {
			entry := g.(object)
			counts[entry["value"].(string)] = entry["count"].(float64)
		}
		if grouped["matched_rows"] != 3.0 || grouped["total_rows"] != 4.0 || len(grouped["groups"].([]any)) != 2 ||
			!reflect.DeepEqual(counts, map[string]float64{"0": 2, "3": 1}) {
			t.Fatalf("incorrect prefix grouping: %v", grouped)
		}

		missing = call("query_data", object{"snapshot_id": id, "filter_column": "idTram", "equals": "99"})
		if missing["matched_rows"] != 0.0 || missing["total_rows"] != 4.0 || missing["next_cursor"] != "" {
			t.Fatal(missing)
		}
	})
	// No original file or in-memory result cache is present on restart.
	compareStdio(t, bin, store, func(call func(string, object) object) {
		nativeReceipt(t, call, "description", s, desc)
		for _, data := range []object{first, page, grouped, missing} {
			nativeReceipt(t, call, "data", s, data)
		}
	})
}

func findEdition(t *testing.T, call func(string, object) object, s object) {
	t.Helper()
	source := s["source"].(object)
	q := object{"language": "en", "query": source["dataset_id"], "limit": 20}
	for {
		result := call("search_datasets", q)
		if result["total"] != 1.0 || len(result["matches"].([]any)) != 1 {
			t.Fatalf("expected one result for %s", source["dataset_id"])
		}
		hit := result["matches"].([]any)[0].(object)
		if hit["dataset_id"] != source["dataset_id"] || hit["publisher"] != source["publisher"] {
			t.Fatal("source identity mismatch")
		}
		for _, edition := range hit["editions"].([]any) {
			e := edition.(object)
			if e["snapshot_id"] == s["snapshot_id"] {
				if e["sha256"] != source["input"].(object)["sha256"] || e["parser"] != source["parser"] || e["transform"] != source["transform"] || e["month"] != source["declared_month"] {
					t.Fatal("catalogue edition differs from imported manifest")
				}
				return
			}
		}
		if result["next_cursor"] == "" {
			t.Fatalf("catalogue omitted snapshot %s", s["snapshot_id"])
		}
		q["cursor"] = result["next_cursor"]
	}
}

// CIVIC_INVENTORY is a private JSON array of the CLI import responses from
// all 33 source families. The separate Dispensari capture is optional.
func TestNativeReferenceStdio(t *testing.T) {
	path := os.Getenv("CIVIC_INVENTORY")
	if path == "" {
		t.Skip("set CIVIC_INVENTORY to check all installed source families")
	}
	store := os.Getenv("CIVIC_STORE")
	if store == "" {
		t.Fatal("CIVIC_STORE must refer to the prepared inventory")
	}
	b, err := os.ReadFile(path)
	check(t, err)
	var inventory []object
	check(t, json.Unmarshal(b, &inventory))
	bin := binaries(t)
	datasets := map[string]bool{}
	for _, s := range inventory {
		src := s["source"].(object)
		datasets[src["dataset_id"].(string)] = true
		// Each edition gets a fresh session with its own deadline. A large
		// historical archive cannot consume another edition's timeout.
		t.Run(src["input"].(object)["file"].(string), func(t *testing.T) {
			compareStdio(t, bin, store, func(call func(string, object) object) {
				findEdition(t, call, s)
				desc := call("describe_dataset", object{"snapshot_id": s["snapshot_id"]})
				if desc["snapshot_id"] != s["snapshot_id"] || !reflect.DeepEqual(desc["source"], src) {
					t.Fatal("description differs from installed source")
				}
				nativeReceipt(t, call, "description", s, desc)
				if src["transform"] != "source-table/v1" && src["transform"] != "xema-hourly/v1" {
					return
				}
				if !slices.Contains(desc["tools"].([]any), any("query_data")) {
					t.Fatal("missing query_data capability")
				}
				total := src["clock"].(object)["total"]
				// Select a small field even on editions containing large geometries.
				table := desc["table"].(object)
				if table["rows"] != total || len(table["columns"].([]any)) != len(table["empty_cells"].([]any)) {
					t.Fatal("table index disagrees with source counts")
				}
				column := table["columns"].([]any)[0].(string)
				data := call("query_data", object{"snapshot_id": s["snapshot_id"], "limit": 1, "columns": []string{column}})
				rows := data["rows"].([]any)
				if data["matched_rows"] != total || data["total_rows"] != total || !reflect.DeepEqual(data["columns"], []any{column}) || len(rows) != 1 || len(rows[0].([]any)) != 1 {
					t.Fatalf("unexpected page counts: total=%v, matched=%v, expected=%v", data["total_rows"], data["matched_rows"], total)
				}
				nativeReceipt(t, call, "data", s, data)
			})
		})
	}
	delete(datasets, "65312eb7-4435-4675-b2ac-854db48c44a1") // Dispensari
	if len(datasets) != 33 {
		t.Fatalf("expected 33 distinct dataset IDs, got %d", len(datasets))
	}
	t.Logf("checked %d snapshots for %d source families plus optional port weather", len(inventory), len(datasets))
}
