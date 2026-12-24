package integration_test

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBulkImportAndStdio(t *testing.T) {
	bin, store := binaries(t), t.TempDir()
	install := func(name, format, body string) string {
		file := filepath.Join(t.TempDir(), name)
		check(t, os.WriteFile(file, []byte(body), 0600))
		pin := object{"dataset_id": name, "format": format, "url": "https://example.org/" + name, "access_date": "2025-02-01", "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}
		return cli(t, bin, store, pin, "import_table", "-archive", file)["table_id"].(string)
	}
	a := install("points", "csv", "id,lat,lon,year\n001,41.5,2,2025\n002,41.4,2.1,2025\n003,41.8,2.2,2024")
	b := install("boundaries", "geojson", `{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"name":"region","year":2025},"geometry":{"type":"Polygon","coordinates":[[[2,41],[3,41],[3,42],[2,42],[2,41]]]}}]}`)
	q := object{"left": object{"table_id": a, "columns": []string{"id"}}, "right": object{"table_id": b}, "grain": "year", "spatial_predicate": "covered_by", "limit": 1, "include_intersection": true}
	compareStdio(t, bin, store, func(call func(string, object) object) {
		profile := call("profile_portal", object{"table_id": b})
		if profile["space"].(object)["selected"].(object)["kind"] != "polygon" {
			t.Fatal(profile)
		}
		for relation, count := range map[string]int{"covered_by": 2, "within": 1, "touches": 1, "boundary_intersects": 1, "intersects": 2} {
			q["spatial_predicate"] = relation
			got := call("join_portals", q)
			if got["total_pairs"] != float64(count) || got["matches"].([]any)[0].(object)["intersection"].(object)["type"] != "Point" {
				t.Fatal(got)
			}
		}
	})
	q["spatial_predicate"] = "covered_by"
	file := filepath.Join(t.TempDir(), "all.ndjson")
	receipt := cli(t, bin, store, q, "export_join", "-out", file)
	data, err := os.ReadFile(file)
	check(t, err)
	if receipt["rows"] != 2.0 || receipt["ndjson_sha256"] != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Fatal(receipt)
	}
}

func TestBulkRealStdio(t *testing.T) {
	dir := os.Getenv("CIVIC_BULK_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_BULK_AUDIT to the Barcelona table audit directory")
	}
	bin, store := binaries(t), filepath.Join(dir, "store")
	var ref struct {
		StreetPairs, SelfPairs                    int
		PointsInDistricts, PointsInNeighbourhoods struct{ Pairs int }
		NeighbourhoodDistrict                     struct{ Intersects, BoundariesMeet, TouchOnly, Overlaps, Within int }
	}
	readPortalFixture(t, filepath.Join(dir, "fixtures/reference.json"), &ref)
	nd := ref.NeighbourhoodDistrict
	query := func(name string) object {
		var q object
		readPortalFixture(t, filepath.Join(dir, "requests", name+".json"), &q)
		return q
	}
	compareStdio(t, bin, store, func(call func(string, object) object) {
		for _, tc := range []struct {
			name  string
			count int
		}{
			{"intersects", nd.Intersects}, {"boundary_intersects", nd.BoundariesMeet}, {"contains", nd.Within},
			{"covers", nd.Within}, {"overlaps", nd.Overlaps}, {"touches", nd.TouchOnly}, {"live", nd.Intersects},
			{"overlay", nd.Overlaps}, {"outline", nd.BoundariesMeet}, {"by-street", ref.StreetPairs}, {"many", ref.SelfPairs},
			{"district", ref.PointsInDistricts.Pairs}, {"mixed", ref.PointsInDistricts.Pairs}, {"neighbourhood", ref.PointsInNeighbourhoods.Pairs},
		} {
			q := query(tc.name)
			got := call("join_portals", q)
			if got["total_pairs"] != float64(tc.count) || got["execution"] == nil {
				t.Fatalf("%s count %v, want %d", tc.name, got["total_pairs"], tc.count)
			}
			if tc.name == "many" && (got["execution"].(object)["tested_pairs"] != 0.0 || got["next_offset"] != 27000003.0) {
				t.Fatal(got)
			}
			if tc.name == "mixed" && got["left"].(object)["excluded"].(object)["missing_space"] != 2.0 {
				t.Fatal(got)
			}
			if tc.name == "outline" || tc.name == "overlay" {
				if got["matches"].([]any)[0].(object)["intersection"] == nil {
					t.Fatal("missing overlay")
				}
			}
		}
	})
}

func TestBulkRealExport(t *testing.T) {
	dir := os.Getenv("CIVIC_BULK_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_BULK_AUDIT to the Barcelona table audit directory")
	}
	bin, store := binaries(t), filepath.Join(dir, "store")
	type counts struct {
		Pairs, SameCode int
		ByCode          map[string]int
	}
	var ref struct{ PointsInDistricts, PointsInNeighbourhoods counts }
	readPortalFixture(t, filepath.Join(dir, "fixtures/reference.json"), &ref)
	for _, tc := range []struct {
		name, left, right string
		want              counts
	}{
		{"district", "districte", "Codi_Districte", ref.PointsInDistricts},
		{"neighbourhood", "barri", "codi_barri", ref.PointsInNeighbourhoods},
	} {
		var q object
		readPortalFixture(t, filepath.Join(dir, "requests", tc.name+".json"), &q)
		path := filepath.Join(t.TempDir(), "pairs.ndjson")
		receipt := cli(t, bin, store, q, "export_join", "-out", path)
		f, err := os.Open(path)
		check(t, err)
		hash := sha256.New()
		sc := bufio.NewScanner(io.TeeReader(f, hash))
		got := counts{ByCode: map[string]int{}}
		last := -1
		for sc.Scan() {
			var m struct {
				Index int               `json:"left_offset"`
				Left  map[string]string `json:"left_values"`
				Right map[string]string `json:"right_values"`
			}
			check(t, json.Unmarshal(sc.Bytes(), &m))
			if m.Index <= last {
				t.Fatalf("expected a single match per address in input order at %d", m.Index)
			}
			last = m.Index
			got.Pairs++
			code := m.Right[tc.right]
			got.ByCode[code]++
			if m.Left[tc.left] == code {
				got.SameCode++
			}
		}
		check(t, sc.Err())
		check(t, f.Close())
		if !reflect.DeepEqual(got, tc.want) || receipt["rows"] != float64(got.Pairs) || receipt["ndjson_sha256"] != fmt.Sprintf("%x", hash.Sum(nil)) {
			t.Fatalf("%s export differs from independent reference: %+v", tc.name, got)
		}
	}
}

func TestBulkRegional(t *testing.T) {
	dir := os.Getenv("CIVIC_BULK_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_BULK_AUDIT to the Catalonia table audit directory")
	}
	bin, store := binaries(t), filepath.Join(dir, "store")
	var q object
	readPortalFixture(t, filepath.Join(dir, "requests", "catalonia.json"), &q)
	if len(q["right"].(object)["table_ids"].([]any)) != 2 || q["same_municipality"] != nil || q["left"].(object)["match_fields"] != nil {
		t.Fatal("expected a pure spatial join on two partitions")
	}
	compareStdio(t, bin, store, func(call func(string, object) object) {
		got := call("join_portals", q)
		if got["total_pairs"] != 947.0 || got["left"].(object)["matched_rows"] != 947.0 || got["right"].(object)["matched_rows"] != 947.0 {
			t.Fatal(got)
		}
		if got["execution"].(object)["tested_pairs"].(float64) > 10000 {
			t.Fatal("ineffective bounding box index")
		}
	})
	path := filepath.Join(t.TempDir(), "municipal.ndjson")
	receipt := cli(t, bin, store, q, "export_join", "-out", path)
	f, err := os.Open(path)
	check(t, err)
	defer f.Close()
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var pair object
		check(t, json.Unmarshal(sc.Bytes(), &pair))
		code := pair["right_values"].(object)["codimuni"].(string)
		if seen[code] || code != pair["left_values"].(object)["codi_municipi"] {
			t.Fatal(pair)
		}
		seen[code] = true
	}
	check(t, sc.Err())
	if len(seen) != 947 || receipt["rows"] != 947.0 {
		t.Fatal(len(seen))
	}
}
