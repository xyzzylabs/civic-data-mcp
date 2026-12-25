package integration_test

import (
	"crypto/sha256"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func TestScaleStdio(t *testing.T) {
	bin, store := binaries(t), t.TempDir()
	install := func(body string) any {
		path := filepath.Join(t.TempDir(), "observations.csv")
		check(t, os.WriteFile(path, []byte(body), 0600))
		pin := object{"dataset_id": "sites", "format": "csv", "url": "https://example.org/sites", "access_date": "2024-06-01", "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
		return cli(t, bin, store, pin, "import_table", "-archive", path)["table_id"]
	}
	a := install("site_id,value,unit\n01,0.2,m\n01,0.1,m\n02,,kg")
	b := install("site_id,value,unit\n01,1,m\n03,2,m")
	compareStdio(t, bin, store, func(call func(string, object) object) {
		agg := call("aggregate_table", object{"table_ids": []any{a, b}, "filters": object{"unit": "m"}, "group_by": []string{"site_id"}, "value": "value", "limit": 1})
		if agg["selected_rows"] != 4.0 || agg["numeric"].(object)["sum"] != "3.3" || agg["groups"].([]any)[0].(object)["numeric"].(object)["sum"] != "1.3" || agg["next_offset"] != 1.0 {
			t.Fatal(agg)
		}
		measured := call("check_compatibility", object{"left": object{"table_id": a}, "right": object{"table_id": b}, "mode": "shared_key"})
		if measured["total_pairs"] != 2.0 || measured["cardinality"] != "many_to_one" || measured["join_result_sha256"] != call("join_portals", measured["join"].(object))["result_sha256"] {
			t.Fatal(measured)
		}
	})
}

func TestScaleRealBarcelona(t *testing.T) {
	base := os.Getenv("CIVIC_BULK_AUDIT")
	if base == "" {
		t.Skip("set CIVIC_BULK_AUDIT for the pinned Barcelona audit")
	}
	bin, store := binaries(t), filepath.Join(base, "store")
	request := func(name string) object {
		var q object
		readPortalFixture(t, filepath.Join(base, "requests", name+".json"), &q)
		return q
	}
	compareStdio(t, bin, store, func(call func(string, object) object) {
		for _, name := range []string{"by-street", "many", "intersects", "district"} {
			q := request(name)
			var baseline object
			readPortalFixture(t, filepath.Join(base, "joins", name+".json"), &baseline)
			if name == "intersects" {
				delete(q, "spatial_predicate")
			}
			r := call("check_compatibility", q)
			if r["status"] != "matched" || r["join_result_sha256"] != baseline["result_sha256"] || r["total_pairs"] != baseline["total_pairs"] {
				t.Fatalf("%s drift: %v, %v, %v", name, r["status"], r["total_pairs"], r["join_result_sha256"])
			}
			if name == "many" && (r["shared_source"] != true || r["cardinality"] != "many_to_many") {
				t.Fatal(r)
			}
			t.Log(name, r["total_pairs"], r["cardinality"], r["join_result_sha256"])
		}
	})
	// Distinct portal datasets only. A Girona point falls inside the
	// Girona polygon and outside the first page of Barcelona neighbourhoods.
	temp := t.TempDir()
	var entries []portalcatalog.Entry
	for _, source := range [][2]string{{"girona", "right"}, {"girona", "left"}, {"live", "right"}} {
		id := request(source[0])[source[1]].(object)["capture_ids"].([]any)[0].(string)
		page, err := portals.CopyCapture(t.Context(), store, temp, id)
		check(t, err)
		profile, err := portalcatalog.Profile(page)
		check(t, err)
		e := portalcatalog.Entry{Portal: page.Portal, DatasetID: page.Request.DatasetID, CaptureID: id, Status: "sampled", Rows: len(page.Rows), More: page.More, Profile: &profile, Attempts: []portals.Attempt{{Code: "sampled", CaptureID: id}}}
		e.Modes = portalcatalog.Modes(e, e)
		entries = append(entries, e)
	}
	receipt, err := portalcatalog.Install(temp, portalcatalog.Assemble(entries))
	check(t, err)
	compareStdio(t, bin, temp, func(call func(string, object) object) {
		catalog := call("search_portal_catalog", object{"catalog_id": receipt.CatalogID, "with_capture_id": entries[0].CaptureID, "verify_matches": true, "mode": "space"})
		if catalog["total"] != 2.0 {
			t.Fatal(catalog)
		}
		hit := catalog["datasets"].([]any)[0].(object)
		r := hit["verification"].(object)
		if r["partial"] != false || r["status"] != "matched" || r["join_result_sha256"] != call("join_portals", hit["suggestion"].(object)["join"].(object))["result_sha256"] {
			t.Fatal(r)
		}
		miss := catalog["datasets"].([]any)[1].(object)
		empty := miss["verification"].(object)
		if empty["partial"] != true || empty["status"] != "no_overlap" || empty["total_pairs"] != 0.0 || miss["suggestion"].(object)["join"] != nil {
			t.Fatal(empty)
		}
		t.Log("verified catalog page", r["total_pairs"], empty["status"], empty["partial"])
	})
}

// Independently count the raw CSV keys without either portal decoder. These
// are file-level size and multiplicity checks only, with no clock alignment.
func TestScaleTrafficStdio(t *testing.T) {
	dir := os.Getenv("CIVIC_SCALE_QA")
	if dir == "" {
		t.Skip("set CIVIC_SCALE_QA to the prepared eight-file traffic test directory")
	}
	store := filepath.Join(dir, "store")
	var q object
	readPortalFixture(t, filepath.Join(dir, "requests", "infer.json"), &q)
	ids := func(side string) []any { return q[side].(object)["table_ids"].([]any) }
	counts := func(parts []any) (map[string]int64, map[string]int64) {
		if len(parts) != 4 {
			t.Fatal(len(parts))
		}
		codes, states := map[string]int64{}, map[string]int64{}
		for _, id := range parts {
			path := filepath.Join(store, "portal-tables", id.(string), "source")
			f, err := os.Open(path)
			check(t, err)
			r := csv.NewReader(f)
			r.ReuseRecord = true
			header, err := r.Read()
			check(t, err)
			if len(header) != 4 || header[0] != "idTram" || header[2] != "estatActual" {
				t.Fatal("unexpected TRAMS schema")
			}
			for {
				row, err := r.Read()
				if err == io.EOF {
					break
				}
				check(t, err)
				codes[row[0]]++
				states[row[2]]++
			}
			check(t, f.Close())
		}
		return codes, states
	}
	left, ls := counts(ids("left"))
	right, rs := counts(ids("right"))
	var pairs int64
	for key, n := range left {
		pairs += n * right[key]
	}
	if pairs < 1<<32 {
		t.Fatal("expected a large 64-bit join")
	}
	q["offset"] = pairs - 3
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		for _, test := range []struct {
			name   string
			states map[string]int64
		}{{"left", ls}, {"right", rs}} {
			a := call("aggregate_table", object{"table_ids": ids(test.name), "group_by": []string{"estatActual"}})
			if a["total_groups"] != float64(len(test.states)) || a["next_offset"] != nil {
				t.Fatal("missing groups")
			}
			for _, group := range a["groups"].([]any) {
				g := group.(object)
				k := g["key"].([]any)[0].(string)
				if g["rows"] != float64(test.states[k]) {
					t.Fatal(test.name, k, g["rows"], test.states[k])
				}
			}
			t.Log(test.name, a["selected_rows"], a["groups_sha256"])
		}
		result := call("check_compatibility", q)
		if result["total_pairs"] != float64(pairs) || result["cardinality"] != "many_to_many" || result["status"] != "matched" || result["same_dataset"] != true {
			t.Fatal(result)
		}
		page := call("join_portals", result["join"].(object))
		if page["next_offset"] != nil || len(page["matches"].([]any)) != 3 || page["result_sha256"] != result["join_result_sha256"] {
			t.Fatal("last page differs")
		}
		for _, raw := range page["matches"].([]any) {
			m := raw.(object)
			if m["left_values"].(object)["idTram"] != m["right_values"].(object)["idTram"] {
				t.Fatal("key mismatch")
			}
		}
		t.Log("exact equality pairs", pairs, result["join_result_sha256"])
	})
}
