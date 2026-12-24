package integration_test

import (
	"os"
	"testing"
)

func TestResearchQualityOffline(t *testing.T) {
	root, id := os.Getenv("CIVIC_QUALITY_STORE"), os.Getenv("CIVIC_QUALITY_ID")
	if root == "" || id == "" {
		t.Skip("set CIVIC_QUALITY_STORE and CIVIC_QUALITY_ID for the two-year quality report")
	}
	compareStdio(t, binaries(t), root, func(call func(string, object) object) {
		read := func(period string, hours float64) object {
			result := call("get_research_quality", object{"quality_sha256": id, "period": period})
			if result["quality_sha256"] != id || result["period"] != period || result["hours"] != hours || len(result["districts"].([]any)) != 10 || result["caution"] == "" {
				t.Fatal("wrong quality report", period)
			}
			return result
		}
		all := read("all", 17544)
		if all["bicing_hours"] != 16471.0 || all["xema_strict_hours"] != 4004.0 || all["xema_checked_hours"] != 15015.0 || all["observed_or_port_hours"] != 17208.0 {
			t.Fatal("unexpected city coverage")
		}
		var cells, both, events float64
		for _, v := range all["districts"].([]any) {
			d := v.(object)
			cells += d["cell_hours"].(float64)
			both += d["both_usable"].(float64)
			events += d["secondary_with_noise"].(float64)
		}
		if cells != 32895000 || both != 9262656 || events != 592893 {
			t.Fatal(cells, both, events)
		}
		if read("2024", 8784)["xema_strict_hours"] != 54.0 || read("2025-11", 720)["bicing_hours"] != 0.0 {
			t.Fatal("changed monthly or yearly reference")
		}
	})
}
