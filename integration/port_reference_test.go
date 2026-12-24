package integration_test

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func TestPortStdio(t *testing.T) {
	bin, store, dir := binaries(t), t.TempDir(), t.TempDir()
	check(t, fixture.Write(dir, fixture.Rows))
	noise := cli(t, bin, store, nil, "import", "-levels", "-manifest", filepath.Join(dir, "inputs.json"), "-archive", filepath.Join(dir, fixture.Stem+".zip"), "-month", "2026-01")["snapshot_id"]
	equipment := importSpatialFile(t, bin, store, "XarxaSoroll_EquipsMonitor_Soroll.csv", `Id_Instal,Codi_Carrer,Tipus_Via,Nom_Carrer,Num_Carrer,Codi_Barri,Nom_Barri,Codi_Districte,Nom_Districte,Latitud,Longitud,Data_Instalacio,Data_DesInstalacio,Font
A,1,C,Test,1,1,Test,1,Test,41.387,2.17,2025-01-01,,TEST
`)
	// The six UTC end labels from 23:10 through 00:00 cover local midnight.
	// A value at 23:00 belongs to the previous hour.
	var csv strings.Builder
	fmt.Fprintln(&csv, `"TIMESTAMP","RECORD","VV_S_WVT","DV_D1_WVT","VV10m3Seg_Max","DV10m3Seg_SMM","PRE_Avg","TEM_Avg","HUM_Avg","RAD_Avg","PLU_Tot"`)
	start := time.Date(2026, 1, 1, 23, 0, 0, 0, time.UTC)
	for i := 0; i <= 12; i++ {
		end := start.Add(time.Duration(i) * 10 * time.Minute)
		temp, rain := "10.000", "0"
		switch {
		case i == 0:
			temp, rain = "21.000", "9.000"
		case i == 6:
			temp = "16.000"
		case i > 6:
			temp, rain = "12.000", "0.100"
			if i == 8 {
				temp = `"NAN"`
			}
		}
		fmt.Fprintf(&csv, `"%s",%d,1,90,3,90,1010,%s,70,0,%s`+"\n", end.Format("2006-01-02 15:04:05"), i, temp, rain)
	}
	port := importSpatialFile(t, bin, store, "2026_01-dispensari_opd_10m.csv", csv.String())
	q := object{
		"noise_snapshot_id": noise, "equipment_snapshot_id": equipment,
		"weather_snapshot_id": port, "weather_station": "dispensari",
		"lat": 41.387, "lon": 2.17, "radius_m": 500, "crs": "EPSG:4326",
		"start": "2026-01-02T00:00:00+01:00", "end": "2026-01-02T03:00:00+01:00", "timezone": "Europe/Madrid", "grain": "hour",
	}
	var result object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		coverage := call("get_weather_coverage", object{"snapshot_id": port, "start": q["start"], "end": q["end"], "timezone": q["timezone"], "grain": "hour"})
		sta := coverage["stations"].([]any)[0].(object)
		if sta["temperature_hours"] != 1.0 || sta["precipitation_hours"] != 2.0 || sta["zero_precipitation_hours"] != 1.0 || sta["positive_precipitation_hours"] != 1.0 || sta["complete_hours"] != 1.0 || sta["incomplete_hours"] != 2.0 || sta["temperature_slots"].(object)["absent"] != 6.0 {
			t.Fatal(coverage)
		}
		r := call("get_evidence", object{"evidence_id": coverage["evidence_id"]})
		if r["weather_coverage"].(object)["evidence_id"] != coverage["evidence_id"] {
			t.Fatal(r)
		}
		result = call("query_spatial", q)
		rows := result["rows"].([]any)
		if len(rows) != 3 || result["daily_context"] != nil {
			t.Fatalf("expected three hourly rows: %v", result)
		}
		first := rows[0].(object)
		dry := first["weather"].(object)
		if first["start"] != q["start"] || first["noise"].(object)["reporting_ids"] != 1.0 || dry["temperature_c"] != 11.0 || dry["precipitation_mm"] != 0.0 {
			t.Fatalf("wrong UTC interval or lost dry hour: %v", first)
		}
		for _, key := range []string{"temperature_coverage", "precipitation_coverage"} {
			c := dry[key].(object)
			if c["usable_unflagged"] != 6.0 || c["valid"] != 0.0 {
				t.Fatalf("unexpected %s for unflagged Port samples: %v", key, c)
			}
		}
		partial := rows[1].(object)["weather"].(object)
		temps := partial["temperature_coverage"].(object)
		if v, ok := partial["temperature_c"]; !ok || v != nil || temps["usable_unflagged"] != 5.0 || temps["missing_value"] != 1.0 || partial["precipitation_mm"] != 0.6 {
			t.Fatalf("missing temperature must leave rain intact: %v", partial)
		}
		empty := rows[2].(object)["weather"].(object)
		for field, coverage := range map[string]string{"temperature_c": "temperature_coverage", "precipitation_mm": "precipitation_coverage"} {
			if v, ok := empty[field]; !ok || v != nil || empty[coverage].(object)["absent"] != 6.0 {
				t.Fatalf("unexpected carry into empty hour: %v", empty)
			}
		}
	})
	verifySpatialReceipt(t, bin, store, result)
}

// TestPortReferenceStdio checks two separately calculated Port hours against
// the same 500 m municipal baseline as TestSpatialReferenceStdio.
func TestPortReferenceStdio(t *testing.T) {
	id := os.Getenv("CIVIC_PORT_ID")
	if id == "" {
		t.Skip("set CIVIC_PORT_ID to enable the private Port reference check")
	}
	for _, key := range []string{"CIVIC_STORE", "CIVIC_LEVEL_ID", "CIVIC_EQUIPMENT_ID", "CIVIC_STATUS_ID", "CIVIC_INFO_ID"} {
		if os.Getenv(key) == "" {
			t.Fatalf("missing %s for the private Port check", key)
		}
	}
	const rawSHA = "c45e144af4a8f4145ec119bed174b1c6ce8c578ab8a6d0bf51f208357b7afaa5"
	bin, store := binaries(t), os.Getenv("CIVIC_STORE")
	q := object{
		"noise_snapshot_id": os.Getenv("CIVIC_LEVEL_ID"), "equipment_snapshot_id": os.Getenv("CIVIC_EQUIPMENT_ID"),
		"status_snapshot_id": os.Getenv("CIVIC_STATUS_ID"), "info_snapshot_id": os.Getenv("CIVIC_INFO_ID"),
		"weather_snapshot_id": id, "weather_station": "dispensari",
		"lat": 41.387, "lon": 2.17, "radius_m": 500, "crs": "EPSG:4326",
		"timezone": "Europe/Madrid", "grain": "hour", "location_policy": "observed",
	}
	var rainy object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		coverage := call("get_weather_coverage", object{"snapshot_id": id, "start": "2025-04-01T00:00:00+02:00", "end": "2025-05-01T00:00:00+02:00", "timezone": "Europe/Madrid", "grain": "hour"})
		sta := coverage["stations"].([]any)[0].(object)
		if sta["complete_hours"] != 720.0 || sta["positive_precipitation_hours"] != 16.0 || sta["zero_precipitation_hours"] != 704.0 || sta["precipitation_slots"].(object)["usable_unflagged"] != 4320.0 {
			t.Fatal(coverage)
		}
		for _, tc := range []struct {
			start, end                                 string
			temperature, rain, low, high, fresh, bikes float64
		}{
			{"2025-04-01T12:00:00+02:00", "2025-04-01T13:00:00+02:00", 15.993333333333334, 0, 51.8, 76.4, 15, 209},
			{"2025-04-26T21:00:00+02:00", "2025-04-26T22:00:00+02:00", 14.705, 3.8, 61.3, 72, 16, 172},
		} {
			q["start"], q["end"] = tc.start, tc.end
			result := call("query_spatial", q)
			h := spatialHour(t, result)
			levels := h["noise"].(object)["levels"].(object)
			b, w := h["bicing"].(object), h["weather"].(object)
			if h["start"] != tc.start || h["both_reporting"] != true || levels["rows"] != 60.0 || levels["min"] != tc.low || levels["max"] != tc.high || b["fresh_ids"] != tc.fresh || b["bikes"] != tc.bikes {
				t.Fatalf("%s: municipal baseline changed: %v", tc.start, h)
			}
			if got, ok := w["temperature_c"].(float64); !ok || math.Abs(got-tc.temperature) > 1e-10 || w["precipitation_mm"] != tc.rain {
				t.Fatalf("%s: incorrect Port aggregate: %v", tc.start, w)
			}
			for _, key := range []string{"temperature_coverage", "precipitation_coverage"} {
				c := w[key].(object)
				if c["usable_unflagged"] != 6.0 || c["valid"] != 0.0 {
					t.Fatalf("%s: unexpected %s: %v", tc.start, key, c)
				}
			}
			if tc.rain > 0 {
				rainy = result
			}
		}
		receipt := call("get_evidence", object{"evidence_id": rainy["evidence_id"]})
		for _, source := range receipt["additional_sources"].([]any) {
			s := source.(object)
			if s["snapshot_id"] == id {
				if s["source"].(object)["input"].(object)["sha256"] != rawSHA {
					t.Fatal("Port capture digest mismatch")
				}
				return
			}
		}
		t.Fatal("missing Port snapshot in the spatial receipt")
	})
	verifySpatialReceipt(t, bin, store, rainy)
}
