package integration_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func compareAndReplay(t *testing.T, bin, store string, q object) object {
	t.Helper()
	var result object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		result = call("compare_periods", q)
	})
	id, ok := result["evidence_id"].(string)
	if !ok || id == "" {
		t.Fatal("missing comparison evidence ID")
	}
	// Resolve the receipt in a new server before repeating any comparison.
	compareStdio(t, bin, store, func(call func(string, object) object) {
		receipt := call("get_evidence", object{"evidence_id": id})
		if receipt["evidence_id"] != id || !reflect.DeepEqual(receipt["comparison"], result) {
			t.Fatal("comparison changed after restart")
		}
		want := map[any]bool{}
		for key, value := range q {
			if strings.HasSuffix(key, "_snapshot_id") {
				want[value] = true
			}
		}
		got := map[any]bool{receipt["snapshot_id"]: true}
		extra, _ := receipt["additional_sources"].([]any)
		for _, source := range extra {
			got[source.(object)["snapshot_id"]] = true
		}
		if len(extra)+1 != len(want) || !reflect.DeepEqual(got, want) {
			t.Fatalf("comparison sources %v, want %v", got, want)
		}
	})
	return result
}

func checkComparison(t *testing.T, result object, section string, want map[string]float64) {
	t.Helper()
	got, ok := result[section].(object)
	if !ok {
		t.Fatalf("missing comparison section %s", section)
	}
	for k, value := range want {
		if n, ok := got[k].(float64); !ok || math.Abs(n-value) > 1e-9 {
			t.Errorf("%s.%s = %v, want %g", section, k, got[k], value)
		}
	}
}

func TestCompareStdio(t *testing.T) {
	bin, store, dir := binaries(t), t.TempDir(), t.TempDir()
	var rows strings.Builder
	// Two Fridays, two hours each. The last hour lacks one minute.
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.FixedZone("CET", 3600))
	for i, level := range []int{0, 10, 6, 90} {
		h := start.AddDate(0, 0, 7*(i/2)).Add(time.Duration(i%2) * time.Hour)
		for m := range 60 {
			if i == 3 && m == 59 {
				break
			}
			at := h.Add(time.Duration(m)*time.Minute + 38*time.Second)
			fmt.Fprintf(&rows, "%s,%s,A,%d\n", at.UTC().Format(time.RFC3339), at.Format(time.RFC3339), level)
		}
	}
	check(t, fixture.Write(dir, rows.String()))
	archive := filepath.Join(dir, fixture.Stem+".zip")
	noise := cli(t, bin, store, nil, "import", "-energy", "-manifest", filepath.Join(dir, "inputs.json"), "-archive", archive, "-month", "2026-01")["snapshot_id"]
	check(t, os.Remove(archive))
	equipment := importSpatialFile(t, bin, store, "XarxaSoroll_EquipsMonitor_Soroll.csv", `Id_Instal,Codi_Carrer,Tipus_Via,Nom_Carrer,Num_Carrer,Codi_Barri,Nom_Barri,Codi_Districte,Nom_Districte,Latitud,Longitud,Data_Instalacio,Data_DesInstalacio,Font
A,1,C,Test,1,1,Test,1,Test,41.387,2.17,2025-01-01,,TEST
`)
	result := compareAndReplay(t, bin, store, object{
		"noise_snapshot_id": noise, "equipment_snapshot_id": equipment, "noise_monitor_id": "A",
		"lat": 41.387, "lon": 2.17, "radius_m": 500, "crs": "EPSG:4326", "timezone": "Europe/Madrid", "grain": "hour",
		"first":  object{"start": "2026-01-02T00:00:00+01:00", "end": "2026-01-02T02:00:00+01:00"},
		"second": object{"start": "2026-01-09T00:00:00+01:00", "end": "2026-01-09T02:00:00+01:00", "precipitation": "any"},
	})
	pooled := 10 * math.Log10((1+10)/2.0)
	checkComparison(t, result, "first", map[string]float64{
		"selected_hours": 2, "selected_dates": 1, "noise_hours": 2, "laeq_db": pooled, "median_hourly_laeq_db": 5,
	})
	checkComparison(t, result, "second", map[string]float64{
		"selected_hours": 2, "selected_dates": 1, "noise_hours": 1, "laeq_db": 6, "median_hourly_laeq_db": 6,
	})
	checkComparison(t, result, "difference", map[string]float64{"laeq_db": pooled - 6})
	checkComparison(t, result["same_weekday_hour"].(object), "laeq_db", map[string]float64{
		"first_hours": 1, "second_hours": 1, "pairs": 1, "first": 0, "second": 6, "difference": -6,
	})
}

// Independent passes over the minute ZIP and Bicing archives supplied the
// expected levels, hourly bike counts and station intersections for this circle.
func TestCompareReferenceStdio(t *testing.T) {
	energy := os.Getenv("CIVIC_ENERGY_ID")
	if energy == "" {
		t.Skip("set CIVIC_ENERGY_ID to enable the private comparison check")
	}
	for _, key := range []string{"CIVIC_STORE", "CIVIC_PORT_ID", "CIVIC_EQUIPMENT_ID", "CIVIC_STATUS_ID", "CIVIC_INFO_ID"} {
		if os.Getenv(key) == "" {
			t.Fatalf("missing %s for the private comparison check", key)
		}
	}
	const start, end = "2025-04-01T00:00:00+02:00", "2025-05-01T00:00:00+02:00"
	result := compareAndReplay(t, binaries(t), os.Getenv("CIVIC_STORE"), object{
		"noise_snapshot_id": energy, "equipment_snapshot_id": os.Getenv("CIVIC_EQUIPMENT_ID"), "noise_monitor_id": "9186",
		"status_snapshot_id": os.Getenv("CIVIC_STATUS_ID"), "info_snapshot_id": os.Getenv("CIVIC_INFO_ID"),
		"weather_snapshot_id": os.Getenv("CIVIC_PORT_ID"), "weather_station": "dispensari",
		"lat": 41.387, "lon": 2.17, "radius_m": 500, "crs": "EPSG:4326",
		"timezone": "Europe/Madrid", "grain": "hour", "location_policy": "observed",
		"first":  object{"start": start, "end": end, "precipitation": "wet"},
		"second": object{"start": start, "end": end, "precipitation": "dry"},
	})
	checkComparison(t, result, "first", map[string]float64{
		"selected_hours": 16, "selected_dates": 6, "bikes_hours": 16, "noise_hours": 16,
		"mean_empty_station_share": 0.02369791666667, "mean_bikes": 157.1875, "mean_bikes_per_station": 10.065625,
		"laeq_db": 63.86216052595, "median_hourly_laeq_db": 60.03728264187,
	})
	checkComparison(t, result, "second", map[string]float64{
		"selected_hours": 704, "selected_dates": 30, "bikes_hours": 704, "noise_hours": 701,
		"mean_empty_station_share": 0.08973071199634, "mean_bikes": 125.89488636364, "mean_bikes_per_station": 8.09595512994,
		"laeq_db": 62.42962377502, "median_hourly_laeq_db": 59.97319198069,
	})
	checkComparison(t, result, "difference", map[string]float64{
		"mean_bikes": 31.29261363636, "mean_bikes_per_station": 1.96966987006, "laeq_db": 1.43253675092,
	})
	matched := result["same_weekday_hour"].(object)
	for _, tc := range []struct {
		key                       string
		first, second, difference float64
	}{
		{"bikes_per_station", 10.065625, 9.56257154304, 0.50305345696},
		{"common_station_empty_share", 0.024131944444444442, 0.04330261752136752, -0.01917067307692308},
		{"common_station_bikes_per_station", 10.06194291819, 9.59017570971, 0.47176720849},
		{"laeq_db", 63.86216052595, 63.62831515914, 0.23384536681},
	} {
		checkComparison(t, matched, tc.key, map[string]float64{
			"first_hours": 16, "second_hours": 53, "pairs": 53,
			"first": tc.first, "second": tc.second, "difference": tc.difference,
		})
	}
}
