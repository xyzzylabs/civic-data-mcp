package integration_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	powerStart = "2025-04-01T00:00:00+02:00"
	powerEnd   = "2025-05-01T00:00:00+02:00"
)

type powerApril struct {
	series          string
	wet, hundredths int
	firstC, lastC   float64
}

// Recount the pinned hourly CSV independently of the importer's index.
// The API export covers whole UTC dates, including 24 padding hours.
func readPowerApril(t *testing.T, store, id string, pin string) powerApril {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(store, id, "source.csv"))
	check(t, err)
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != pin {
		t.Fatal("POWER source differs from the reviewed pin")
	}
	header, body, ok := bytes.Cut(raw, []byte("YEAR,MO,DY,HR,T2M,PRECTOTCORR"))
	if !ok || !bytes.Contains(header, []byte("in UTC")) || !bytes.Contains(header, []byte("mm/hour")) {
		t.Fatal("unexpected hourly POWER export")
	}
	rows, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	check(t, err)
	if len(rows) != 31*24 {
		t.Fatal("expected 31 UTC dates in the April export")
	}
	first := time.Date(2025, 3, 31, 22, 0, 0, 0, time.UTC)
	last := time.Date(2025, 4, 30, 21, 0, 0, 0, time.UTC)
	// Serialize only the selected UTC labels and integer hundredths. The
	// source hash above also covers the coordinates and padding hours.
	digest := sha256.New()
	seen := map[time.Time]bool{}
	var ref powerApril
	for _, row := range rows {
		if len(row) != 6 {
			t.Fatal("unexpected POWER columns")
		}
		at, err := time.Parse("2006,1,2,15", strings.Join(row[:4], ","))
		check(t, err)
		if at.Before(first) || at.After(last) {
			continue
		}
		if seen[at] {
			t.Fatalf("duplicate UTC hour %s", at)
		}
		seen[at] = true
		temp, err := strconv.ParseFloat(row[4], 64)
		check(t, err)
		rain, err := strconv.ParseFloat(row[5], 64)
		check(t, err)
		if temp == -999 || rain < 0 || math.IsNaN(temp) || math.IsNaN(rain) || math.IsInf(temp, 0) || math.IsInf(rain, 0) {
			t.Fatalf("unexpected missing or invalid value in the reviewed April capture at %s", at)
		}
		if at.Equal(first) {
			ref.firstC = temp
		}
		if at.Equal(last) {
			ref.lastC = temp
		}
		if rain > 0 {
			ref.wet++
		}
		t100, p100 := int(math.Round(100*temp)), int(math.Round(100*rain))
		ref.hundredths += p100
		fmt.Fprintf(digest, "%s,%d,%d\n", at.Format(time.RFC3339), t100, p100)
	}
	if len(seen) != 720 {
		t.Fatalf("expected 720 distinct local hours, got %d", len(seen))
	}
	ref.series = fmt.Sprintf("%x", digest.Sum(nil))
	return ref
}

func TestPowerAprilStdio(t *testing.T) {
	store := os.Getenv("CIVIC_POWER_STORE")
	if store == "" {
		t.Skip("set CIVIC_POWER_STORE to the reviewed mixed store including all 15 NASA POWER captures")
	}
	bin := binaries(t)
	cities := cli(t, bin, store, object{}, "list_cities")["cities"].([]any)
	if len(cities) != 15 {
		t.Fatal("unexpected municipal inventory")
	}
	ids := map[string]string{}
	series := map[string]bool{}
	for _, entry := range cities {
		city := entry.(object)["city"].(string)
		t.Run(city, func(t *testing.T) {
			compareStdio(t, bin, store, func(call func(string, object) object) {
				key := city + "-power-2025-04"
				inv := call("discover_sources", object{"city": city, "query": key, "month": "2025-04"})
				if inv["total"] != 1.0 {
					t.Fatal("missing or ambiguous POWER series", inv)
				}
				src := inv["matches"].([]any)[0].(object)
				id, ok := src["pinned_snapshot_id"].(string)
				if !ok || id == "" || src["source_key"] != key || src["dataset_id"] != "pack:"+city+":power" {
					t.Fatal("wrong POWER release", src)
				}
				if other, found := ids[id]; found {
					t.Fatalf("shared snapshot ID with %s", other)
				}
				ids[id] = city
				ref := readPowerApril(t, store, id, src["expected_sha256"].(string))
				plan := call("plan_query", object{"city": city, "datasets": []string{"NASA POWER"}, "month": "2025-04"})
				want := object{"snapshot_id": id, "start": powerStart, "end": powerEnd, "timezone": "Europe/Madrid", "grain": "hour"}
				if plan["status"] != "ready" || plan["tool"] != "get_weather_coverage" || !reflect.DeepEqual(plan["weather_arguments"], want) {
					t.Fatal("wrong POWER plan", plan)
				}
				coverage := call("get_weather_coverage", want)
				ref.checkCoverage(t, city, coverage)
				model := coverage["reanalysis"].(object)
				if model["model"] != "NASA POWER / MERRA-2" || model["city"] != city || model["series_sha256"] != ref.series {
					t.Fatal("wrong model, point selection or hourly digest", model)
				}
				series[ref.series] = true
				lookup := object{"evidence_id": coverage["evidence_id"]}
				receipt := call("get_evidence", lookup)
				source := receipt["source"].(object)
				if !strings.HasPrefix(coverage["evidence_id"].(string), "wx1.") || receipt["snapshot_id"] != id ||
					!reflect.DeepEqual(receipt["weather_coverage"], coverage) || source["dataset_id"] != src["dataset_id"] ||
					source["input"].(object)["sha256"] != src["expected_sha256"] || source["profile"].(object)["city"] != city ||
					!reflect.DeepEqual(source["profile"].(object)["power_point"], model["query_point"]) {
					t.Fatal("POWER coverage replay mismatch")
				}
				ref.checkHourly(t, call, id)
				if city == "reus" {
					checkPowerBundle(t, bin, store, lookup, receipt)
				}
			})
		})
	}
	// Each municipality has its own source pin. Separate query points can
	// share all 720 temperature and precipitation estimates.
	if !t.Failed() && len(series) != 7 {
		t.Fatalf("expected 7 distinct April series across 15 municipal points, got %d", len(series))
	}
}

func (ref powerApril) checkCoverage(t *testing.T, city string, coverage object) {
	t.Helper()
	stations := coverage["stations"].([]any)
	if coverage["hours"] != 720.0 || coverage["slots_per_hour_per_variable"] != 1.0 || len(stations) != 1 {
		t.Fatal(coverage)
	}
	series := stations[0].(object)
	if series["weather_station"] != "power:"+city || series["complete_hours"] != 720.0 || series["incomplete_hours"] != 0.0 ||
		series["positive_precipitation_hours"] != float64(ref.wet) || series["zero_precipitation_hours"] != float64(720-ref.wet) {
		t.Fatal("wrong gridded coverage", series)
	}
	for _, variable := range []string{"temperature", "precipitation"} {
		slots := series[variable+"_slots"].(object)
		if series[variable+"_hours"] != 720.0 || slots["usable_unflagged"] != 720.0 || slots["valid"] != 0.0 {
			t.Fatal("unexpected slot accounting", slots)
		}
	}
}

func checkPowerBundle(t *testing.T, bin, store string, lookup, receipt object) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "power.zip")
	summary := cli(t, bin, store, lookup, "export_evidence", "-out", path)
	target := filepath.Join(t.TempDir(), "restored")
	if !reflect.DeepEqual(cli(t, bin, target, nil, "import_evidence", "-archive", path), summary) {
		t.Fatal("POWER bundle changed")
	}
	compareStdio(t, bin, target, func(replay func(string, object) object) {
		if !reflect.DeepEqual(replay("get_evidence", lookup), receipt) {
			t.Fatal("restored POWER receipt changed")
		}
	})
}

func (ref powerApril) checkHourly(t *testing.T, call func(string, object) object, id string) {
	t.Helper()
	q := object{"snapshot_ids": []string{id}, "grain": "hour", "start": powerStart, "end": powerEnd, "limit": 1}
	page := call("join_sources", q)
	window := page["layers"].([]any)[0].(object)["window"].(object)
	metrics := window["metrics"].(object)
	if page["joint_buckets"] != 720.0 || window["records"] != 720.0 ||
		metrics["precipitation_hundredths_mm"] != float64(ref.hundredths) || metrics["complete_hours"] != 720.0 {
		t.Fatal("wrong POWER monthly sum or coverage", window)
	}
	for _, edge := range []struct {
		at   string
		temp float64
	}{{powerStart, ref.firstC}, {"2025-04-30T23:00:00+02:00", ref.lastC}} {
		if edge.at != powerStart {
			q["start"] = edge.at
			page = call("join_sources", q)
		}
		row := page["rows"].([]any)[0].(object)
		bounds := row["cells"].([]any)[0].(object)["ranges"].(object)["temperature_c"].(object)
		if row["start"] != edge.at || bounds["min"] != edge.temp || bounds["max"] != edge.temp {
			t.Fatalf("wrong local hour %s or temperature %v", edge.at, bounds)
		}
	}
}

func TestPowerSourceSelection(t *testing.T) {
	store := os.Getenv("CIVIC_POWER_STORE")
	if store == "" {
		t.Skip("set CIVIC_POWER_STORE to the reviewed mixed store including all 15 NASA POWER captures")
	}
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		for lang, term := range map[string]string{"en": "NASA POWER", "ca": "reanàlisi meteorològica", "es": "reanálisis meteorológico"} {
			hit := call("search_datasets", object{"city": "girona", "month": "2025-04", "language": lang, "query": term})
			if hit["total"] != 1.0 || hit["matches"].([]any)[0].(object)["dataset_id"] != "pack:girona:power" {
				t.Fatal("unresolved POWER alias", lang, hit)
			}
		}
		p := call("plan_query", object{"city": "girona", "datasets": []string{"weather"}, "month": "2025-04"})
		if p["tool"] != "get_weather_coverage" || p["sources"].([]any)[0].(object)["dataset_id"] != "pack:girona:xema" {
			t.Fatal("unqualified weather no longer selects XEMA", p)
		}
		for _, q := range []object{
			{"city": "reus", "datasets": []string{"XEMA"}, "month": "2025-04"},
			{"city": "girona", "datasets": []string{"pack:reus:power"}, "month": "2025-04"},
			{"datasets": []string{"NASA POWER"}, "month": "2025-04"},
		} {
			if p := call("plan_query", q); p["status"] != "blocked" {
				t.Fatal("silently substituted a source or city", q, p)
			}
		}
	})
}

func TestPowerBarcelonaContext(t *testing.T) {
	store := os.Getenv("CIVIC_POWER_STORE")
	status, info := os.Getenv("CIVIC_STATUS_ID"), os.Getenv("CIVIC_INFO_ID")
	if store == "" || status == "" || info == "" {
		t.Skip("set CIVIC_POWER_STORE and the Bicing status and info IDs for April 2025")
	}
	bin := binaries(t)
	compareStdio(t, bin, store, func(call func(string, object) object) {
		src := call("discover_sources", object{"city": "barcelona", "query": "barcelona-power-2025-04"})["matches"].([]any)[0].(object)
		id := src["pinned_snapshot_id"].(string)
		q := object{"status_snapshot_id": status, "info_snapshot_id": info, "weather_snapshot_id": id, "weather_station": "power:barcelona", "lat": 41.387, "lon": 2.17, "radius_m": 500, "crs": "EPSG:4326", "timezone": "Europe/Madrid", "grain": "hour", "start": powerStart, "end": "2025-04-01T01:00:00+02:00"}
		page := call("query_spatial", q)
		row := page["rows"].([]any)[0].(object)
		if row["weather"].(object)["temperature_c"] != 11.85 || row["bicing"] == nil || !strings.Contains(fmt.Sprint(page["warnings"]), "reanalysis") {
			t.Fatal("missing model context or warning")
		}
		delete(q, "start")
		delete(q, "end")
		q["first"] = object{"start": powerStart, "end": powerEnd, "precipitation": "wet"}
		q["second"] = object{"start": powerStart, "end": powerEnd, "precipitation": "dry"}
		result := call("compare_periods", q)
		if result["first"].(object)["selected_hours"] != 305.0 || result["second"].(object)["selected_hours"] != 415.0 || !strings.Contains(fmt.Sprint(result["rules"]), "modelled") {
			t.Fatal("unexpected hourly classification")
		}
	})
}

// The regional audit stores the 15 built-in points and 15 extra points
// separately from other editions. Replay every referenced model through
// the two public interfaces, including queries outside the default packs.
func TestPowerRegionalReceipts(t *testing.T) {
	root := os.Getenv("CIVIC_POWER_REGION")
	if root == "" {
		t.Skip("set CIVIC_POWER_REGION to the region directory with municipalities.csv and store")
	}
	f, err := os.Open(filepath.Join(root, "municipalities.csv"))
	check(t, err)
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	check(t, err)
	if len(rows) != 948 || len(rows[0]) != 18 {
		t.Fatal("unexpected April coverage table")
	}
	seen := map[string]bool{}
	store := filepath.Join(root, "store")
	compareStdio(t, binaries(t), store, func(call func(string, object) object) {
		for _, row := range rows[1:] {
			if row[7] != "direct" {
				continue
			}
			id := row[16]
			if seen[id] {
				t.Fatalf("duplicate direct snapshot %s", id)
			}
			seen[id] = true
			result := call("get_weather_coverage", object{"snapshot_id": id, "start": powerStart, "end": powerEnd, "timezone": "Europe/Madrid", "grain": "hour"})
			receipt := call("get_evidence", object{"evidence_id": row[17]})
			model := result["reanalysis"].(object)
			if model["city"] != row[9] || model["series_sha256"] != row[15] || result["evidence_id"] != row[17] || !reflect.DeepEqual(result, receipt["weather_coverage"]) {
				t.Fatalf("unreproducible regional coverage for %s", row[0])
			}
			pin := receipt["source"].(object)["input"].(object)["sha256"].(string)
			ref := readPowerApril(t, store, id, pin)
			if ref.series != row[15] {
				t.Fatalf("wrong series for %s", row[0])
			}
			ref.checkCoverage(t, row[9], result)
		}
	})
	if len(seen) != 30 {
		t.Fatalf("expected 30 direct POWER captures, got %d", len(seen))
	}
}
