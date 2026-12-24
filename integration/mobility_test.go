package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The opt-in store contains only the reviewed development inputs. Each
// expected page must also match both encodings from a new stdio server.
func TestAprilMobilityStdio(t *testing.T) {
	store := os.Getenv("CIVIC_MOBILITY_STORE")
	if store == "" {
		t.Skip("requires April 2024 development imports")
	}
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		read := func(tool, path, hash string) object {
			t.Helper()
			b, err := os.ReadFile(filepath.Join("..", "examples", path+".json"))
			check(t, err)
			var q object
			check(t, json.Unmarshal(b, &q))
			result := call(tool, q)
			evidence := result["evidence"].(object)
			field := "output_sha256"
			if tool == "read_mobility_gauges" {
				field = "page_sha256"
			}
			if evidence[field] != hash {
				t.Fatalf("%s changed page %v", path, evidence[field])
			}
			t.Log(path, hash)
			return result
		}
		f := read("read_mobility_flows", "flows/april-2024", "40f6e7b2988593c306502d0691ad069f3a6629780ec9f0c43a6af31bcddc0c86")
		s := f["selection"].(object)
		if f["partial"] != true || len(f["zones"].([]any)) != 10 || s["cells_with_rows"] != 2322.0 || s["absent_cells"] != 78.0 || s["source_rows"] != 23209.0 {
			t.Fatal(s)
		}
		pair := read("read_mobility_flows", "flows/pair", "f159c0de2c4a0f88a977953ee23f3314bd655f4a16ce5163045c13bae500e7e1")
		c := pair["rows"].([]any)[0].(object)
		if c["status"] != "partial" || c["source_rows"] != 16.0 || c["expanded_trips"] != "869.762" || c["trip_km"] != "1093.354" {
			t.Fatal(c)
		}
		q := pair["evidence"].(object)["query"].(object)
		q["origin"], q["destination"] = "0801908", "0801904"
		c = call("read_mobility_flows", q)["rows"].([]any)[0].(object)
		if c["status"] != "absent_in_prefix" || c["expanded_trips"] != nil {
			t.Fatal(c)
		}
		roads := read("read_traffic", "traffic/trams", "3adfa0e9eee017064c8cd485a985cd68ad201c5df287375d651396554a7bcbd0")
		travel := read("read_traffic", "traffic/itineraris", "e755340aceea5f119d4a235b2b7a87bf9a4c25d11e57c3c693fa9a5977acc645")
		for _, result := range []object{roads, travel} {
			if result["expected_hours"] != 720.0 || result["current_hours"] != 581.0 || result["missing_hours"] != 139.0 {
				t.Fatal(result["summary"])
			}
		}
		line := read("read_traffic", "traffic/segment", "008462b29973546e6e9f57fd8694df35d5a3ff28e48b203cf1f1001f9c41edb8")
		if len(line["geometry"].(object)["selected_line_lon_lat"].([]any)) != 2 {
			t.Fatal(line["geometry"])
		}
		g := read("read_mobility_gauges", "gauges/april-2024", "fdedc688768d51162c6e8766c76bd593ca0267fd6fc602dc25085ac4959bd94d")
		near := read("read_mobility_gauges", "gauges/circle", "9c89562a3fe21600e285a8cc750ad732998a4f03351f16eae96029ff4a4498c7")
		if g["summary"].(object)["gauges"] != 838.0 || near["summary"].(object)["numeric"] != 45.0 {
			t.Fatal(g["summary"], near["summary"])
		}
	})
}
