package integration_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// Use the CLI for every pin, including the optional conversion. No data
// paths or scratch directories are supplied to the stdio server.
func diskTable(t *testing.T, bin, store, id, url, date string, data []byte, parquet bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "keys.csv")
	check(t, os.WriteFile(path, data, 0600))
	pin := object{"dataset_id": id, "url": url, "access_date": date, "format": "csv", "sha256": fmt.Sprintf("%x", sha256.Sum256(data))}
	table := cli(t, bin, store, pin, "import_table", "-archive", path)
	if parquet {
		path += ".parquet"
		receipt := cli(t, bin, store, object{"table_id": table["table_id"]}, "export_parquet", "-out", path)
		table = cli(t, bin, store, receipt["derived_pin"].(object), "import_table", "-archive", path)
	}
	return table["table_id"].(string)
}

func TestScaleDiskStdio(t *testing.T) {
	bin, store, scratch := binaries(t), t.TempDir(), t.TempDir()
	const header = "lat,lon,timestamp,site_id\n"
	input := func(rows string, parquet bool) object {
		id := diskTable(t, bin, store, "sites", "https://example.org/sites", "2024-10-28", []byte(header+rows), parquet)
		return object{
			"table_id": id, "space_fields": []string{"lat", "lon"}, "time_fields": []string{"timestamp"},
			"match_fields": []string{"site_id"}, "columns": []string{"site_id", "timestamp"},
		}
	}
	// Preserve the two instants behind a repeated local hour and the leading
	// zero in the ID. The last candidate has the correct keys but is too far.
	a := input("41.38,2.17,2024-10-27T00:10:00Z,01\n41.38,2.17,2024-10-27T01:10:00Z,01\n", false)
	b := input("41.38,2.17,2024-10-27T02:05:00+01:00,01\n"+
		"41.38,2.17,2024-10-27T02:05:00+02:00,01\n"+
		"41.38,2.17,2024-10-27T02:05:00+02:00,1\n"+
		"41.39,2.17,2024-10-27T02:05:00+01:00,01\n", true)
	t.Setenv("TMPDIR", scratch)
	q := object{"left": a, "right": b, "disk_index": true, "pair_radius_m": 25, "grain": "hour", "limit": 1}
	compareStdio(t, bin, store, func(call func(string, object) object) {
		v := call("check_compatibility", q)
		p := call("join_portals", v["join"].(object))
		if v["cardinality"] != "one_to_one" || v["join_result_sha256"] != p["result_sha256"] ||
			p["execution"].(object)["strategy"] != "disk_sorted_grid" || p["total_pairs"] != 2.0 || p["matched_buckets"] != 2.0 ||
			p["next_offset"] != 1.0 {
			t.Fatalf("unexpected disk join: %v", p)
		}
		first := p["matches"].([]any)[0].(object)
		q["offset"] = p["next_offset"]
		last := call("join_portals", q)
		second := last["matches"].([]any)[0].(object)
		if first["left_offset"] != 0.0 || first["right_offset"] != 1.0 || second["left_offset"] != 1.0 || second["right_offset"] != 0.0 ||
			first["bucket"] == second["bucket"] || last["next_offset"] != nil {
			t.Fatal("wrong original row offsets or collapsed clock fold", first, second)
		}
		// Export has zero offset and returns both rows even with a one-row preview.
		path := filepath.Join(store, "matches.ndjson")
		receipt := cli(t, bin, store, v["join"].(object), "export_join", "-out", path)
		data, err := os.ReadFile(path)
		check(t, err)
		if receipt["rows"] != 2.0 || receipt["result"].(object)["result_sha256"] != p["result_sha256"] ||
			receipt["ndjson_sha256"] != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatal("disk export differs from the preview", receipt)
		}
		reader := json.NewDecoder(bytes.NewReader(data))
		for _, want := range []object{first, second} {
			var got object
			check(t, reader.Decode(&got))
			if !reflect.DeepEqual(got, want) {
				t.Fatal("export row differs from paginated match", got, want)
			}
		}
		if reader.Decode(new(object)) != io.EOF {
			t.Fatal("trailing data after last match")
		}
	})
	files, err := os.ReadDir(scratch)
	check(t, err)
	if len(files) != 0 {
		t.Fatalf("temporary index survived server shutdown: %v", files)
	}
}

// Stress both sides beyond materialization limits. This intentionally
// matches months by calendar year, segment and raw current-state code,
// including no-data codes. It does not measure simultaneous traffic.
// Compare derived Parquet against a separate raw CSV frequency count.
func TestScaleDiskTrafficStdio(t *testing.T) {
	orig, qa := os.Getenv("CIVIC_SCALE_QA"), os.Getenv("CIVIC_MATRIX_QA")
	if orig == "" || qa == "" {
		t.Skip("set CIVIC_SCALE_QA and CIVIC_MATRIX_QA to the CSV and Parquet audit directories")
	}
	type key struct{ segment, state string }
	type frequency struct {
		n    int64
		last [3]int
	}
	type table struct {
		input         object
		rows, dropped int
		groups        map[key]*frequency
	}
	load := func(month string) table {
		t.Helper()
		var exported, imported object
		readPortalFixture(t, filepath.Join(qa, month+"-export.json"), &exported)
		readPortalFixture(t, filepath.Join(qa, month+"-import.json"), &imported)
		if !reflect.DeepEqual(exported["derived_pin"], imported["pin"]) || imported["pin"].(object)["format"] != "parquet" {
			t.Fatal("Parquet source chain changed", month)
		}
		src := exported["source"].(object)
		path := filepath.Join(orig, "store", "portal-tables", src["table_id"].(string), "source")
		f, err := os.Open(path)
		check(t, err)
		defer f.Close()
		digest := sha256.New()
		r := csv.NewReader(io.TeeReader(f, digest))
		r.ReuseRecord = true
		header, err := r.Read()
		check(t, err)
		if len(header) < 3 || header[0] != "idTram" || header[1] != "data" || header[2] != "estatActual" {
			t.Fatal("unexpected TRAMS schema")
		}
		in := object{
			"table_id": imported["table_id"], "time_fields": []string{"data"}, "source_timezone": "Europe/Madrid",
			"match_fields": []string{"idTram", "estatActual"}, "columns": []string{"idTram", "estatActual"},
		}
		out := table{input: in, groups: make(map[key]*frequency)}
		for {
			row, err := r.Read()
			if err == io.EOF {
				break
			}
			check(t, err)
			offset := out.rows
			out.rows++
			if len(row[1]) != 14 || !strings.HasPrefix(row[1], "2024"+month) {
				t.Fatal("unexpected TRAMS clock", month, offset)
			}
			// The autumn fold has no UTC offsets under the Madrid assumption.
			if row[1][:10] == "2024102702" {
				out.dropped++
				continue
			}
			k := key{row[0], row[2]}
			n := out.groups[k]
			if n == nil {
				n = &frequency{}
				out.groups[k] = n
			}
			n.n++
			n.last = [3]int{n.last[1], n.last[2], offset}
		}
		if fmt.Sprintf("%x", digest.Sum(nil)) != src["pin"].(object)["sha256"] || src["rows"] != float64(out.rows) ||
			imported["rows"] != src["rows"] || out.rows <= 500000 {
			t.Fatal("invalid traffic reference", month)
		}
		return out
	}
	a, b := load("05"), load("10")
	var pairs, matchedLeft, matchedRight int64
	var tail key
	last := -1
	for k, x := range a.groups {
		if y := b.groups[k]; y != nil {
			pairs += x.n * y.n
			matchedLeft += x.n
			matchedRight += y.n
			if x.last[2] > last {
				last, tail = x.last[2], k
			}
		}
	}
	if pairs < 1<<32 || b.groups[tail].n < 3 || b.dropped == 0 {
		t.Fatal("expected a deep final page and a daylight-saving exclusion")
	}
	t.Logf("raw rows %d x %d, clock exclusions %d, matched rows %d x %d, pairs %d", a.rows, b.rows, b.dropped, matchedLeft, matchedRight, pairs)
	q := object{"disk_index": true, "left": a.input, "right": b.input, "grain": "year", "offset": pairs - 3, "limit": 3}
	compareStdio(t, binaries(t), filepath.Join(qa, "store"), func(call func(string, object) object) {
		v := call("check_compatibility", q)
		if v["status"] != "matched" || v["partial"] != false || v["total_pairs"] != float64(pairs) || v["matched_buckets"] != 1.0 ||
			v["same_dataset"] != true || v["cardinality"] != "many_to_many" || v["execution"].(object)["strategy"] != "disk_sorted" ||
			v["left"].(object)["matched_rows"] != float64(matchedLeft) || v["right"].(object)["matched_rows"] != float64(matchedRight) ||
			v["right"].(object)["excluded"].(object)["invalid_time"] != float64(b.dropped) {
			t.Fatal("traffic key counts differ", v)
		}
		p := call("join_portals", v["join"].(object))
		if p["result_sha256"] != v["join_result_sha256"] || p["next_offset"] != nil || len(p["matches"].([]any)) != 3 {
			t.Fatal("deep page drift")
		}
		for i, item := range p["matches"].([]any) {
			m := item.(object)
			vals := m["left_values"].(object)
			if m["left_offset"] != float64(last) || m["right_offset"] != float64(b.groups[tail].last[i]) || m["bucket"] != "2024" ||
				!reflect.DeepEqual(vals, m["right_values"]) || vals["idTram"] != tail.segment || vals["estatActual"] != tail.state {
				t.Fatal("wrong source row on last page", m)
			}
		}
		stats := p["execution"].(object)
		if stats["disk_runs"].(float64) < 2 || stats["disk_bytes"].(float64) <= 0 || stats["right_key_groups"] != float64(len(b.groups)) {
			t.Fatal("missing spill or merged key groups", stats)
		}
		t.Log("verified deep page", stats, p["result_sha256"])
	})
}

// Partition the actual day-type keys into class 1 versus classes 2–5.
// Positions come from the annual inventory. No measurement values enter
// this test and the partitions are deliberately from the same source.
func TestScaleDiskGaugeStdio(t *testing.T) {
	root := os.Getenv("CIVIC_GAUGE_STORE")
	if root == "" {
		t.Skip("set CIVIC_GAUGE_STORE to the pinned 2024 Barcelona gauge store")
	}
	var pins struct {
		Date   string `json:"access_date"`
		Inputs []struct{ URL, SHA256 string }
	}
	var ids object
	readPortalFixture(t, "../examples/gauges/inputs.json", &pins)
	readPortalFixture(t, "../examples/gauges/april-2024.json", &ids)
	rows := func(index int, key string) [][]string {
		b, err := os.ReadFile(filepath.Join(root, "gauges", ids[key].(string), "source.csv"))
		check(t, err)
		if fmt.Sprintf("%x", sha256.Sum256(b)) != pins.Inputs[index].SHA256 {
			t.Fatal("gauge source drift", key)
		}
		data, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
		check(t, err)
		return data[1:]
	}
	type site struct{ lat, lon float64 }
	sites := map[string]site{}
	for _, r := range rows(0, "inventory_snapshot_id") {
		y, err := strconv.ParseFloat(r[10], 64)
		check(t, err)
		x, err := strconv.ParseFloat(r[9], 64)
		check(t, err)
		id := strings.TrimSpace(r[0])
		if _, exists := sites[id]; exists || id == "" || !(y >= 41.30 && y <= 41.48 && x >= 2.05 && x <= 2.25) {
			t.Fatal("duplicate site or unsupported inventory position", id)
		}
		sites[id] = site{y, x}
	}
	const radius, rad = 25, math.Pi / 180
	// Independent exhaustive comparison, retaining IDs at shared locations.
	neighbors := 0
	points := map[[2]site]bool{}
	for _, a := range sites {
		for _, b := range sites {
			x := (a.lon - b.lon) * math.Cos((a.lat+b.lat)*rad/2)
			if 6371000*rad*math.Hypot(x, a.lat-b.lat) <= radius {
				neighbors++
				points[[2]site{a, b}] = true
			}
		}
	}
	type cell struct {
		id           string
		month, class int
	}
	seen := map[cell]bool{}
	var tables [2]bytes.Buffer
	for i := range tables {
		tables[i].WriteString("site_id,lat,lon,year,month,day_class\n")
	}
	for _, r := range rows(1, "profile_snapshot_id") {
		id := strings.TrimSpace(r[1])
		month, err := strconv.Atoi(r[2])
		check(t, err)
		class, err := strconv.Atoi(r[3])
		check(t, err)
		k := cell{id, month, class}
		p, ok := sites[id]
		if !ok || seen[k] || r[0] != "2024" || month < 1 || month > 12 || class < 1 || class > 5 {
			t.Fatal("unexpected gauge key", k)
		}
		seen[k] = true
		i := 0
		if class != 1 {
			i = 1
		}
		fmt.Fprintf(&tables[i], "%s,%v,%v,2024,%d,%d\n", id, p.lat, p.lon, month, class)
	}
	if len(seen) != len(sites)*12*5 {
		t.Fatal("incomplete profile grid")
	}
	bin, store := binaries(t), t.TempDir()
	side := func(i int) object {
		id := diskTable(t, bin, store, "derived-gauge-keys", pins.Inputs[1].URL+"#profile-keys", pins.Date, tables[i].Bytes(), i == 1)
		return object{
			"table_id": id, "time_fields": []string{"year", "month"}, "space_fields": []string{"lat", "lon"},
			"columns": []string{"site_id", "month", "day_class"},
		}
	}
	total := neighbors * 12 * 4
	q := object{"left": side(0), "right": side(1), "pair_radius_m": radius, "grain": "month", "offset": total - 7, "limit": 7}
	compareStdio(t, bin, store, func(call func(string, object) object) {
		regular := call("join_portals", q)
		q["disk_index"] = true
		disk := call("join_portals", q)
		if disk["left"].(object)["matched_rows"] != float64(len(sites)*12) ||
			disk["right"].(object)["matched_rows"] != float64(len(sites)*12*4) || disk["execution"].(object)["strategy"] != "disk_sorted_grid" ||
			disk["total_pairs"] != float64(total) || disk["distinct_point_pairs"] != float64(len(points)) || disk["matched_buckets"] != 12.0 ||
			disk["next_offset"] != nil || len(disk["matches"].([]any)) != 7 || !reflect.DeepEqual(regular["matches"], disk["matches"]) ||
			regular["total_pairs"] != disk["total_pairs"] {
			t.Fatal("gauge spatial join drift", disk)
		}
		t.Log("profile keys", len(seen), "distinct position pairs", len(points), "pairs", total, "execution", disk["execution"], disk["result_sha256"])
	})
}
