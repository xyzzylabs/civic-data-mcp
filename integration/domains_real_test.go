package integration_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
)

// Each session has just one domain provider. All inputs are local, pinned
// snapshots. CIVIC_DOMAIN_STORE is the observation cache for the April examples.
func TestUniversalDomainsRealStdio(t *testing.T) {
	audit := os.Getenv("CIVIC_UNIVERSAL_AUDIT")
	if audit == "" {
		t.Skip("set CIVIC_UNIVERSAL_AUDIT to the private audit root")
	}
	audit, err := filepath.Abs(audit)
	check(t, err)
	bin := universalBin(t)
	legacy := filepath.Join(audit, "..", "bin", "0.32.0")
	fixture := func(t *testing.T, name string) object {
		t.Helper()
		var data object
		readPortalFixture(t, filepath.Join(audit, name+".json"), &data)
		return data
	}
	open := func(t *testing.T, module, store string) func(string, object) object {
		t.Helper()
		if store == "" {
			t.Skip("set CIVIC_DOMAIN_STORE to the April observation cache")
		}
		session := openUniversal(t, bin, store, []string{module})
		return func(tool string, q object) object {
			t.Helper()
			got := session.call(t, tool, q)
			original := tool
			if tool == "get_weather_evidence" || tool == "get_spatial_evidence" {
				original = "get_evidence"
			}
			if !reflect.DeepEqual(got, cli(t, legacy, store, q, original)) {
				t.Fatalf("%s changed from 0.32.0", tool)
			}
			t.Log(tool, "matches 0.32.0")
			return got
		}
	}

	cache := os.Getenv("CIVIC_DOMAIN_STORE")
	t.Run("spatial", func(t *testing.T) {
		read := open(t, "spatial", cache)
		area := read("query_spatial", fixture(t, "port-weather-april-2025/area"))
		if !reflect.DeepEqual(area, fixture(t, "port-weather-april-2025/answer")) || area["window_hours"] != 1.0 {
			t.Fatal("spatial replay changed")
		}
		row := area["rows"].([]any)[0].(object)
		if row["noise"].(object)["levels"].(object)["rows"] != 60.0 || row["bicing"].(object)["fresh_rows"] != 192.0 || row["weather"].(object)["precipitation_mm"] != 3.8 {
			t.Fatal("the hourly join lost observations")
		}
		periods := read("compare_periods", fixture(t, "compare-april-2025/comparison"))
		if !reflect.DeepEqual(periods, fixture(t, "compare-april-2025/answer")) || periods["first"].(object)["selected_hours"] != 16.0 || periods["second"].(object)["selected_hours"] != 704.0 {
			t.Fatal("April rain and dry hours changed")
		}
		for _, test := range []struct {
			key    string
			answer object
		}{{"spatial", area}, {"comparison", periods}} {
			receipt := read("get_spatial_evidence", object{"evidence_id": test.answer["evidence_id"]})
			if !reflect.DeepEqual(receipt[test.key], test.answer) {
				t.Fatalf("spatial evidence did not reproduce %s", test.key)
			}
		}
	})

	t.Run("weather", func(t *testing.T) {
		read := open(t, "weather", cache)
		for _, test := range []struct {
			query, archive string
			stations       int
			complete, wet  float64
		}{
			{"coverage-query", "coverage", 1, 720, 16},
			{"xema-query", "xema-coverage", 3, 48, 0},
		} {
			coverage := read("get_weather_coverage", fixture(t, "port-weather-april-2025/"+test.query))
			if !reflect.DeepEqual(coverage, fixture(t, "port-weather-april-2025/"+test.archive)) || coverage["hours"] != 720.0 || len(coverage["stations"].([]any)) != test.stations {
				t.Fatalf("%s April coverage changed", test.archive)
			}
			receipt := read("get_weather_evidence", object{"evidence_id": coverage["evidence_id"]})
			if !reflect.DeepEqual(receipt["weather_coverage"], coverage) {
				t.Fatalf("%s evidence did not reproduce coverage", test.archive)
			}
			for _, value := range coverage["stations"].([]any) {
				station := value.(object)
				if station["complete_hours"] != test.complete || station["positive_precipitation_hours"] != test.wet {
					t.Fatalf("unexpected coverage for %s", station["weather_station"])
				}
			}
		}
	})
	t.Run("weather-power", func(t *testing.T) {
		read := open(t, "weather", filepath.Join(audit, "power-april-2025", "region", "store"))
		receipt := fixture(t, "power-april-2025/receipts/reus")
		expected := receipt["weather_coverage"].(object)
		got := read("get_weather_coverage", expected["request"].(object))
		station := got["stations"].([]any)[0].(object)
		if !reflect.DeepEqual(got, expected) || station["weather_station"] != "power:reus" || station["complete_hours"] != 720.0 {
			t.Fatal("Reus POWER coverage changed")
		}
		if !reflect.DeepEqual(read("get_weather_evidence", object{"evidence_id": got["evidence_id"]}), receipt) {
			t.Fatal("Reus POWER evidence changed")
		}
	})

	t.Run("portals", func(t *testing.T) {
		read := open(t, "portals", filepath.Join(audit, "qa031", "store"))
		assessment := func(name, decision string, total float64) object {
			t.Helper()
			page := read("read_catalog_expansion", fixture(t, "qa031/requests/"+name))
			if !reflect.DeepEqual(page, fixture(t, "qa031/"+name)) || page["total"] != total {
				t.Fatalf("%s catalog expansion changed", name)
			}
			hit := page["checks"].([]any)[0].(object)
			quality := read("assess_join_quality", hit["assessment"].(object))
			if !reflect.DeepEqual(quality, fixture(t, "qa031/"+name+"-quality")) || quality["decision"] != decision || quality["result_sha256"] != hit["quality_sha256"] {
				t.Fatalf("%s quality assessment changed", name)
			}
			return hit
		}
		blocked := assessment("blocked", "blocked", 1)
		if read("check_compatibility", blocked["assessment"].(object))["status"] != "insufficient_precision" {
			t.Fatal("an unsupported daily join should remain blocked")
		}
		hit := assessment("example", "needs_review", 33)
		q := hit["assessment"].(object)
		capture := read("replay_portal", object{"capture_id": hit["left_capture_id"]})
		profile := read("profile_portal", q["left"].(object))
		if len(capture["rows"].([]any)) != 5 || profile["scope"].(object)["rows"] != 410.0 {
			t.Fatal("portal preview or profile size changed")
		}
		compat := read("check_compatibility", q)
		join := read("join_portals", q)
		if compat["status"] != "matched" || compat["total_pairs"] != 980.0 || join["total_pairs"] != 980.0 || compat["join_result_sha256"] != join["result_sha256"] {
			t.Fatal("yearly radius match differs from compatibility assessment")
		}
	})
	t.Run("portals-matrix", func(t *testing.T) {
		read := open(t, "portals", filepath.Join(audit, "qa030", "store"))
		page := read("read_catalog_matrix", fixture(t, "qa030/requests/combined"))
		if page["total"] != 40.0 {
			t.Fatal("unexpected catalog matrix size")
		}
	})
}

// A synthetic March DST month exercises the research reader without access
// to any study data. Also reject a report whose bytes changed under the same ID.
func TestUniversalResearchFixture(t *testing.T) {
	report := struct {
		research.QualityIDs
		Periods []research.QualityPeriod `json:"periods"`
	}{QualityIDs: research.QualityIDs{Schema: "research-quality/v1", Dataset: strings.Repeat("a", 64), Evidence: strings.Repeat("b", 64)}}
	for _, label := range []string{"2024-03", "2024", "all"} {
		p := research.QualityPeriod{Period: label, Hours: 743, Bicing: 740, Events: 2, Unresolved: 1, Strict: 20, Checked: 500, Observed: 680, Power: 743}
		for i := 1; i <= 10; i++ {
			p.Districts = append(p.Districts, research.QualityDistrict{
				Code: fmt.Sprintf("%02d", i), Name: fmt.Sprintf("District %d", i), Cells: 1, CellHours: 743,
				Noise: 400, Bicing: 590, Both: 350, Strict: 5, Checked: 300, Secondary: 2, SecondaryNoise: 1,
			})
		}
		report.Periods = append(report.Periods, p)
	}
	raw, err := json.Marshal(report)
	check(t, err)
	id := fmt.Sprintf("%x", sha256.Sum256(raw))
	store := t.TempDir()
	file := filepath.Join(store, "quality", id+".json")
	check(t, os.Mkdir(filepath.Dir(file), 0700))
	check(t, os.WriteFile(file, raw, 0600))
	session := openUniversal(t, universalBin(t), store, []string{"research"})
	q := object{"quality_sha256": id, "period": "2024-03"}
	got := session.call(t, "get_research_quality", q)
	if got["quality_sha256"] != id || got["hours"] != 743.0 || len(got["districts"].([]any)) != 10 {
		t.Fatal("unexpected quality report")
	}
	if audit := os.Getenv("CIVIC_UNIVERSAL_AUDIT"); audit != "" {
		legacy := filepath.Join(audit, "..", "bin", "0.32.0")
		if !reflect.DeepEqual(got, cli(t, legacy, store, q, "get_research_quality")) {
			t.Fatal("quality report changed from 0.32.0")
		}
	}
	check(t, os.WriteFile(file, append(raw, ' '), 0600))
	result, err := session.client.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_research_quality", Arguments: q})
	check(t, err)
	if !result.IsError {
		t.Fatal("accepted a modified quality report")
	}
}
