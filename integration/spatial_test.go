package integration_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func importSpatialFile(t *testing.T, bin, store, name, contents string) string {
	t.Helper()
	dir := t.TempDir()
	path, manifest := filepath.Join(dir, name), filepath.Join(dir, "inputs.json")
	data := []byte(contents)
	check(t, os.WriteFile(path, data, 0600))
	pin := object{"synthetic": true, "file": name, "sha256": fmt.Sprintf("%x", sha256.Sum256(data))}
	raw, err := json.Marshal(object{"access_date": "2026-02-01", "inputs": []object{pin}})
	check(t, err)
	check(t, os.WriteFile(manifest, raw, 0600))
	result := cli(t, bin, store, nil, "import", "-archive", path, "-manifest", manifest, "-month", "2026-01")
	check(t, os.Remove(path))
	return result["snapshot_id"].(string)
}

func verifySpatialReceipt(t *testing.T, bin, store string, result object) {
	t.Helper()
	id, ok := result["evidence_id"].(string)
	if !ok || id == "" {
		t.Fatal("missing spatial evidence ID")
	}
	// Start a new server and resolve the evidence before reissuing any query.
	compareStdio(t, bin, store, func(call func(string, object) object) {
		receipt := call("get_evidence", object{"evidence_id": id})
		request := result["request"].(object)
		sources := map[any]bool{receipt["snapshot_id"]: true}
		for _, source := range receipt["additional_sources"].([]any) {
			sources[source.(object)["snapshot_id"]] = true
		}
		for _, field := range []string{"noise_snapshot_id", "equipment_snapshot_id", "status_snapshot_id", "info_snapshot_id", "weather_snapshot_id"} {
			if id, ok := request[field]; ok && !sources[id] {
				t.Fatalf("evidence omitted the source for %s", field)
			}
		}
		if receipt["evidence_id"] != id || !reflect.DeepEqual(receipt["spatial"], result) {
			t.Fatalf("spatial evidence changed after restart: %v", receipt)
		}
	})
}

func spatialHour(t *testing.T, page object) object {
	t.Helper()
	rows, ok := page["rows"].([]any)
	if !ok || len(rows) != 1 {
		t.Fatalf("expected exactly one hour: %v", page)
	}
	return rows[0].(object)
}

func TestSpatialStdio(t *testing.T) {
	if _, err := exec.LookPath("bsdtar"); err != nil {
		t.Skip("synthetic Bicing archives require bsdtar")
	}
	bin, store, dir := binaries(t), t.TempDir(), t.TempDir()
	check(t, fixture.Write(dir, fixture.Rows))
	archive := filepath.Join(dir, fixture.Stem+".zip")
	noise := cli(t, bin, store, nil, "import", "-levels", "-manifest", filepath.Join(dir, "inputs.json"), "-archive", archive, "-month", "2026-01")["snapshot_id"]
	check(t, os.Remove(archive))
	// A and the first location of station 11 fall within 500 m.
	// Station 22 also lies inside but its only report is 901 seconds old.
	equipment := importSpatialFile(t, bin, store, "XarxaSoroll_EquipsMonitor_Soroll.csv", `Id_Instal,Codi_Carrer,Tipus_Via,Nom_Carrer,Num_Carrer,Codi_Barri,Nom_Barri,Codi_Districte,Nom_Districte,Latitud,Longitud,Data_Instalacio,Data_DesInstalacio,Font
A,1,C,Test,1,1,Test,1,Test,41.387,2.17,2025-01-01,,TEST
B,1,C,Test,2,1,Test,1,Test,41.397,2.17,2025-01-01,,TEST
`)
	start := time.Date(2026, 1, 1, 23, 0, 0, 0, time.UTC).Unix()
	status := importBicing(t, bin, store, "ESTACIONS", fmt.Sprintf(`station_id,num_bikes_available,num_bikes_available_types.mechanical,num_bikes_available_types.ebike,num_docks_available,last_reported,is_charging_station,status,is_installed,is_renting,is_returning,traffic,last_updated,ttl,V1
11,4,2,2,4,%[1]d,TRUE,IN_SERVICE,1,1,1,NA,%[1]d,0,NA
22,5,3,2,3,%[4]d,TRUE,IN_SERVICE,1,1,1,NA,%[1]d,0,NA
11,0,0,0,8,%[2]d,TRUE,IN_SERVICE,1,1,1,NA,%[2]d,0,NA
11,7,3,4,1,%[3]d,TRUE,IN_SERVICE,1,1,1,NA,%[3]d,0,NA
33,NA,NA,NA,2,%[5]d,TRUE,IN_SERVICE,1,1,1,NA,%[5]d,0,NA
44,2,2,0,3,%[5]d,TRUE,IN_SERVICE,1,1,1,NA,%[5]d,0,NA
`, start, start+300, start+600, start-901, start+7200))
	info := importBicing(t, bin, store, "INFORMACIO", fmt.Sprintf(`station_id,name,physical_configuration,lat,lon,altitude,address,cross_street,post_code,capacity,is_charging_station,short_name,nearby_distance,x_ride_code_support,rental_uris,is_valet_station,last_updated,ttl,V1
11,Test A,ELECTRICBIKESTATION,41.387,2.17,1,NA,NA,NA,8,TRUE,11,1000,TRUE,NA,NA,%[1]d,0,NA
22,Test B,ELECTRICBIKESTATION,41.387,2.17,1,NA,NA,NA,8,TRUE,22,1000,TRUE,NA,NA,%[1]d,0,NA
11,Test A,ELECTRICBIKESTATION,41.397,2.17,1,NA,NA,NA,8,TRUE,11,1000,TRUE,NA,NA,%[2]d,0,NA
33,Test C,ELECTRICBIKESTATION,41.387,2.17,1,NA,NA,NA,8,TRUE,33,1000,TRUE,NA,NA,%[3]d,0,NA
44,Test D,ELECTRICBIKESTATION,41.387,2.17,1,NA,NA,NA,8,TRUE,44,1000,TRUE,NA,NA,%[4]d,0,NA
`, start, start+600, start+7200, start+7201))
	weather := importSpatialFile(t, bin, store, "xema-2026-01.json", `[
{"codi_estacio":"X4","codi_variable":"32","data_lectura":"2026-01-01T23:00:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"8.1"},
{"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-01-01T23:00:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"0"},
{"codi_estacio":"X4","codi_variable":"32","data_lectura":"2026-01-01T23:30:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"8.4"},
{"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-01-01T23:30:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"0"},
{"codi_estacio":"X4","codi_variable":"35","data_lectura":"2026-01-02T00:00:00.000","codi_base":"SH","codi_estat":"V","valor_lectura":"1.5"}
]`)
	q := object{
		"noise_snapshot_id": noise, "equipment_snapshot_id": equipment, "status_snapshot_id": status, "info_snapshot_id": info,
		"weather_snapshot_id": weather, "weather_station": "X4",
		"lat": 41.387, "lon": 2.17, "radius_m": 500, "crs": "EPSG:4326",
		"start": "2026-01-02T00:00:00+01:00", "end": "2026-01-02T02:00:00+01:00", "timezone": "Europe/Madrid", "grain": "hour",
		"location_policy": "observed", "limit": 1,
	}
	var first object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		first = call("query_spatial", q)
		hour := spatialHour(t, first)
		if hour["both_reporting"] != true || hour["shared_cells"] != 1.0 || hour["fresh_shared_cells"] != 1.0 {
			t.Fatalf("expected one co-reporting cell: %v", hour)
		}
		n, b, w := hour["noise"].(object), hour["bicing"].(object), hour["weather"].(object)
		levels := n["levels"].(object)
		if n["outside_ids"] != 1.0 || n["reporting_ids"] != 1.0 || levels["rows"] != 2.0 || levels["min"] != 41.0 || levels["max"] != 42.0 {
			t.Fatalf("expected A only: %v", n)
		}
		if b["outside_rows"] != 1.0 || b["fresh_rows"] != 2.0 || b["reporting_ids"] != 2.0 || b["fresh_ids"] != 1.0 || b["bikes"] != 0.0 {
			t.Fatalf("last fresh in-range stock should be zero: %v", b)
		}
		if w["temperature_c"] != 8.25 || w["precipitation_mm"] != 0.0 {
			t.Fatalf("expected complete UTC half-hours: %v", w)
		}
		cursor, ok := first["next_cursor"].(string)
		if !ok || cursor == "" {
			t.Fatal("expected second hour")
		}
		q["cursor"] = cursor
		second := call("query_spatial", q)
		empty := spatialHour(t, second)
		n, b, w = empty["noise"].(object), empty["bicing"].(object), empty["weather"].(object)
		if second["next_cursor"] != "" || empty["both_reporting"] != false || empty["shared_cells"] != 0.0 || w["precipitation_coverage"].(object)["absent"] != 1.0 {
			t.Fatalf("expected an empty hour with one missing half-hour of rain: %v", second)
		}
		if empty["start"] != "2026-01-02T01:00:00+01:00" || n["reporting_ids"] != 0.0 || b["reporting_ids"] != 0.0 {
			t.Fatalf("unexpected second hour: %v", empty)
		}
		for field, layer := range map[string]object{"levels": n, "bikes": b, "temperature_c": w, "precipitation_mm": w} {
			if value, ok := layer[field]; !ok || value != nil {
				t.Fatalf("expected explicit null for %s: %v", field, empty)
			}
		}
		delete(q, "cursor")
		q["location_policy"] = "stable"
		stable := spatialHour(t, call("query_spatial", q))["bicing"].(object)
		if stable["excluded_moved_rows_citywide"] != 3.0 || stable["reporting_ids"] != 1.0 || stable["fresh_ids"] != 0.0 || stable["bikes"] != nil {
			t.Fatalf("moved station should be excluded: %v", stable)
		}
		q["location_policy"], q["radius_m"] = "observed", 1500
		wider := spatialHour(t, call("query_spatial", q))
		if wider["bicing"].(object)["bikes"] != 7.0 || wider["noise"].(object)["levels"].(object)["min"] != 0.0 {
			t.Fatalf("larger radius should include the new position and monitor B: %v", wider)
		}
		// Station 33 is fresh with a missing bike count. Station 44 first appears one second too late.
		delete(q, "noise_snapshot_id")
		delete(q, "equipment_snapshot_id")
		delete(q, "weather_station")
		delete(q, "weather_snapshot_id")
		q["start"], q["end"] = "2026-01-02T02:00:00+01:00", "2026-01-02T03:00:00+01:00"
		solo := spatialHour(t, call("query_spatial", q))
		one := solo["bicing"].(object)
		if solo["noise"] != nil || solo["both_reporting"] != nil || one["fresh_ids"] != 1.0 || one["unlocated_rows_citywide"] != 1.0 || one["missing_bike_ids"] != 1.0 || one["bikes"] != nil {
			t.Fatalf("future location or missing inventory: %v", solo)
		}

	})
	verifySpatialReceipt(t, bin, store, first)
}

// The expected counts come from a separate pass over the four publisher
// files with bsdtar and encoding/csv, independent of the snapshot indexes.
func TestSpatialReferenceStdio(t *testing.T) {
	if os.Getenv("CIVIC_LEVEL_ID") == "" {
		t.Skip("set CIVIC_LEVEL_ID to enable the private spatial reference check")
	}
	for _, key := range []string{"CIVIC_STORE", "CIVIC_EQUIPMENT_ID", "CIVIC_STATUS_ID", "CIVIC_INFO_ID"} {
		if os.Getenv(key) == "" {
			t.Fatalf("missing %s for the private spatial check", key)
		}
	}
	bin, store := binaries(t), os.Getenv("CIVIC_STORE")
	q := object{
		"noise_snapshot_id": os.Getenv("CIVIC_LEVEL_ID"), "equipment_snapshot_id": os.Getenv("CIVIC_EQUIPMENT_ID"),
		"status_snapshot_id": os.Getenv("CIVIC_STATUS_ID"), "info_snapshot_id": os.Getenv("CIVIC_INFO_ID"),
		"lat": 41.387, "lon": 2.17, "radius_m": 500, "crs": "EPSG:4326", "location_policy": "observed",
		"start": "2025-04-01T12:00:00+02:00", "end": "2025-04-01T13:00:00+02:00", "timezone": "Europe/Madrid", "grain": "hour",
	}
	if daily := os.Getenv("CIVIC_DAILY_ID"); daily != "" {
		q["weather_snapshot_id"] = daily
		q["weather_station"] = "X4"
	}
	var result object
	compareStdio(t, bin, store, func(call func(string, object) object) {
		result = call("query_spatial", q)
		hour := spatialHour(t, result)
		if q["weather_station"] != nil {
			days := result["daily_context"].([]any)
			if len(days) != 1 || !reflect.DeepEqual(days[0], object{"date": "2025-04-01", "tm": 14.6, "ppt": 0.0}) || hour["weather"] != nil {
				t.Fatalf("unexpected daily or hourly context %v, %v", days, hour["weather"])
			}
		}
		n, b := hour["noise"].(object), hour["bicing"].(object)
		levels := n["levels"].(object)
		if n["registered_ids"] != 2.0 || n["nearest_reporting"].(object)["id"] != "9186" || n["reporting_ids"] != 1.0 || levels["rows"] != 60.0 || levels["min"] != 51.8 || levels["max"] != 76.4 {
			t.Fatalf("noise does not match independent count: %v", n)
		}
		if b["rows"] != 180.0 || b["fresh_rows"] != 180.0 || b["reporting_ids"] != 15.0 || b["fresh_ids"] != 15.0 || b["bikes"] != 209.0 {
			t.Fatalf("Bicing does not match independent count: %v", b)
		}
	})
	verifySpatialReceipt(t, bin, store, result)
}
