package integration_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Opt-in only. Compare the CLI with both MCP representations, including
// the last page, a partial hour and a pair with no reported observations.
func TestMITMSFullDayStdio(t *testing.T) {
	store := os.Getenv("CIVIC_MITMS_DAY_STORE")
	if store == "" {
		t.Skip("requires the complete 1 April 2024 MITMS development snapshot")
	}
	example := func(name string) object {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "examples", "flows", name+".json"))
		check(t, err)
		var q object
		check(t, json.Unmarshal(b, &q))
		return q
	}
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		read := func(q object, hash string) object {
			t.Helper()
			r := call("read_mobility_flows", q)
			e := r["evidence"].(object)
			trips := e["inputs"].(object)["trips"].(object)
			if r["partial"] != false || e["trip_byte_range"] != nil || trips["bytes"] != 188391631.0 || trips["sha256"] != "13392f4123f924c78fd8e053d8e5aab8aaaa8a99a72f9b068111ce1584822535" {
				t.Fatal("wrong daily revision", e)
			}
			if hash != "" && e["output_sha256"] != hash {
				t.Fatal("unexpected receipt", e)
			}
			t.Logf("Query %s, output %s", e["query_sha256"], e["output_sha256"])
			return r
		}
		q := example("full-day")
		day := read(q, "78596fee3e40ef2ad92e84e589b31789922e5dcf2f156c223bbe364392fa0480")
		summary := day["selection"].(object)
		audit := day["audit"].(object)
		if audit["complete_source_rows"] != 18641569.0 || audit["internal_rows_with_na_age_or_sex"] != 22257.0 || summary["source_rows"] != 223136.0 || summary["cells_with_rows"] != 2398.0 || summary["absent_cells"] != 2.0 || day["next_offset"] != 4.0 {
			t.Fatal(audit, summary)
		}
		totals := object{"expanded_trips": "2700885.214", "trip_km": "4734371.310"}
		q["offset"] = 2396
		last := read(q, "")
		if !reflect.DeepEqual(day["reported_totals"], totals) || !reflect.DeepEqual(last["reported_totals"], totals) || last["next_offset"] != nil || last["rows"].([]any)[3].(object)["periodo"] != "23" {
			t.Fatal("daily totals or pagination", last)
		}
		pair := read(example("full-pair"), "034127122f8f259466fb0ff7a1a40a1171576a7213055a8f520d5df83bcd853e")
		r := pair["rows"].([]any)[0].(object)
		if r["source_rows"] != 172.0 || r["expanded_trips"] != "1912.964" || r["trip_km"] != "2743.357" || r["status"] != "reported" {
			t.Fatal(r)
		}
		gap := example("unreported")
		for _, hour := range []string{"03", "04"} {
			if hour == "04" {
				gap["periodo"], gap["destination"] = "04", "0801904"
			}
			missing := read(gap, "")
			c := missing["rows"].([]any)[0].(object)
			if c["status"] != "unreported" || c["source_rows"] != 0.0 || c["expanded_trips"] != nil || c["trip_km"] != nil || missing["reported_totals"] != nil {
				t.Fatal(missing)
			}
		}
		q = example("full-day")
		q["periodo"] = "04"
		hour := read(q, "")
		if hour["selection"].(object)["cells_with_rows"] != 99.0 || hour["reported_totals"].(object)["expanded_trips"] != "22774.205" {
			t.Fatal(hour)
		}
	})
}
