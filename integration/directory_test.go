package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
)

func TestUniversalDirectoryDiscovery(t *testing.T) {
	store := t.TempDir()
	raw := []byte(`{"dataset":[{"identifier":"r","title":"Rainfall","publisher":{"name":"North Water Agency"},"distribution":[{"accessURL":"https://data.example.org/r"}]}]}`)
	f := filepath.Join(t.TempDir(), "data.json")
	check(t, os.WriteFile(f, raw, 0600))
	rec, err := sourcedir.Install(t.Context(), store, f, "https://data.example.org/data.json", "2025-02-01", snapshot.Hash(raw), false)
	check(t, err)
	s := openUniversal(t, universalBin(t), store, []string{"sourcedir", "explore", "indicators"})
	listing := s.call(t, "list_directories", object{})
	if listing["total"] != float64(1) {
		t.Fatal(listing)
	}
	rows := s.call(t, "discover_apis", object{"directory_id": rec.ID})
	if rows["total"] != float64(1) || rows["rows"].([]any)[0].(object)["endpoint"] != "https://data.example.org/r" {
		t.Fatal(rows)
	}
	hits := s.call(t, "search", object{"directory_id": rec.ID, "origin": "directory", "query": "rainfall"})
	if hits["total"] != float64(1) {
		t.Fatal(hits)
	}
	// Keep saved editions separate from pages of the same publisher.
	revised := []byte(`{"dataset":[{"identifier":"r","title":"Rainfall by station","publisher":{"name":"North Water Agency"}}]}`)
	check(t, os.WriteFile(f, revised, 0600))
	next, err := sourcedir.Install(t.Context(), store, f, rec.Source.URL, "2025-02-02", snapshot.Hash(revised), false)
	check(t, err)
	request := object{"directory_ids": []string{rec.ID, next.ID}, "changes_only": true}
	history := s.call(t, "source_history", request)
	if history["total"] != 1.0 {
		t.Fatal(history)
	}
	series := history["rows"].([]any)[0].(object)
	versions := series["versions"].([]any)
	if series["dataset_id"] != "r" || len(versions) != 2 || versions[0].(object)["status"] != "baseline" || versions[1].(object)["status"] != "metadata_changed" {
		t.Fatal(series)
	}
	path := filepath.Join(t.TempDir(), "history.csv")
	receipt := cli(t, s.bin, store, request, append(s.opts, "export_result", "-tool", "source_history", "-format", "csv", "-out", path)...)
	exported, err := os.ReadFile(path)
	check(t, err)
	if receipt["rows"] != 1.0 || receipt["sha256"] != snapshot.Hash(exported) {
		t.Fatal(receipt)
	}

	// Directory metadata alone cannot authorize an indicator comparison.
	defs := s.call(t, "list_indicators", object{})
	if defs["total"] != float64(0) {
		t.Fatal(defs)
	}

	// A second publisher uses the same portal and title. Directory entries
	// alone cannot establish compatible measurement definitions or values.
	more := []byte(`{"dataset":[{"identifier":"s","title":"Rainfall","publisher":{"name":"South Water Agency"}}]}`)
	check(t, os.WriteFile(f, more, 0600))
	second, err := sourcedir.Install(t.Context(), store, f, "https://data.example.org/page2.json", "2025-02-01", snapshot.Hash(more), false)
	check(t, err)
	ids := []string{rec.ID, second.ID}
	catalog := s.call(t, "semantic_catalog", object{"directory_ids": ids, "dataset_id": "r"})
	inventory := catalog["inventory"].(object)
	if catalog["total"] != 1.0 || inventory["sources"] != 2.0 ||
		inventory["with_publisher_label"] != 2.0 || inventory["comparison_definitions"] != 0.0 {
		t.Fatal(catalog)
	}
	source := catalog["rows"].([]any)[0].(object)
	if source["directory_id"] != rec.ID || source["publisher"] != "North Water Agency" ||
		source["publisher_field"] != "publisher.name" || source["status"] != "metadata_only" {
		t.Fatal(source)
	}
	audit := s.call(t, "audit_equivalence", object{"directory_ids": ids, "cross_publisher_only": true, "exact_titles_only": true})
	if audit["total"] != 1.0 || audit["possible_pairs"] != 1.0 {
		t.Fatal(audit)
	}
	pair := audit["rows"].([]any)[0].(object)
	if pair["cross_portal"] != false || pair["publisher_relation"] != "different_labels" ||
		pair["verdict"] != "title_candidate" || pair["schema_relation"] != "unknown" || pair["mapping"] != nil {
		t.Fatal(pair)
	}

	// Register explicit measurement contracts and verify the full projection
	// across distinct table pins, reversed rows, renamed fields and units.
	mapping := func(key, publisher, unit, values string) object {
		data := []byte("area,year," + unit + "\n" + values)
		id := diskTable(t, s.bin, store, key, "https://data.example.org/"+key, "2025-02-01", data, false)
		return object{"source_key": key, "table_id": id, "publisher": publisher, "indicator": "annual_rainfall", "label": "Annual precipitation",
			"territory_field": "area", "territory_level": "region", "period_field": "year", "value_field": unit,
			"method": "annual-depth/v1", "universe": "Regional stations", "quality": "Validated", "grain": "year", "clock": "UTC",
			"start": "2023", "end_exclusive": "2025", "summary": "sum", "unit": unit}
	}
	north := mapping("north", "North Water Agency", "cm", "01,2023,1.5\n01,2024,0\n")
	south := mapping("south", "South Water Agency", "mm", "01,2024,0\n01,2023,15\n")
	data, err := json.Marshal(object{"version": "civic-indicators/v1", "mappings": []object{north, south}})
	check(t, err)
	check(t, os.WriteFile(filepath.Join(store, "indicator-catalog.json"), data, 0600))
	mapped := s.call(t, "semantic_catalog", object{"origin": "mapping"})
	if mapped["total"] != 2.0 || mapped["inventory"].(object)["comparison_definitions"] != 2.0 {
		t.Fatal(mapped)
	}
	sources := map[string]any{}
	for _, v := range mapped["rows"].([]any) {
		row := v.(object)
		sources[row["source_key"].(string)] = row["source_id"]
	}
	verified := s.call(t, "audit_equivalence", object{
		"origin": "mapping", "left_id": sources["south"], "right_id": sources["north"],
		"verify": true, "cross_publisher_only": true,
	})
	if verified["total"] != 1.0 {
		t.Fatal(verified)
	}
	item := verified["rows"].([]any)[0].(object)
	projection := item["mapping"].(object)
	if item["verdict"] != "equivalent_definition" || projection["status"] != "equivalent_projection" ||
		projection["equal_values"] != 2.0 || projection["different_values"] != 0.0 ||
		projection["left_table_id"] != south["table_id"] || projection["right_table_id"] != north["table_id"] ||
		projection["mapping_sha256"] != snapshot.Hash(data) {
		t.Fatal(item)
	}
}
