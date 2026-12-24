package service

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

func TestElapsedHourPaging(t *testing.T) {
	for _, tc := range []struct{ a, b, next string }{
		{"2026-03-29T01:00:00+01:00", "2026-03-29T04:00:00+02:00", "2026-03-29T03:00:00+02:00"},
		{"2026-10-25T02:00:00+02:00", "2026-10-25T03:00:00+01:00", "2026-10-25T02:00:00+01:00"},
	} {
		q := SpatialRequest{Start: tc.a, End: tc.b, Limit: 1, Timezone: "Europe/Madrid"}
		first, n, rows, next, err := q.window()
		if err != nil || n != 2 || rows != 1 || next == "" || first.Location().String() != q.Timezone {
			t.Fatal(first, n, rows, next, err)
		}
		q.Cursor = next
		second, _, _, last, err := q.window()
		if err != nil || last != "" || second.Format(time.RFC3339) != tc.next || second.Sub(first) != time.Hour {
			t.Fatal(second, last, err)
		}
		q.Radius = 900
		_, _, _, _, err = q.window()
		code(t, err, "invalid_request")
	}
}

func TestSpatialInvalidInputs(t *testing.T) {
	base := SpatialRequest{NoiseID: "noise", EquipmentID: "equipment", CRS: "EPSG:4326", Lat: 41.38, Lon: 2.16, Radius: 500, Timezone: "Europe/Madrid", Grain: "hour", Start: "2026-03-29T01:00:00+01:00", End: "2026-03-29T04:00:00+02:00"}
	for _, edit := range []func(*SpatialRequest){
		func(q *SpatialRequest) { q.Start = "2026-03-29T02:00:00+01:00" },
		func(q *SpatialRequest) { q.Lat = 2.16; q.Lon = 41.38 },
		func(q *SpatialRequest) { q.CRS = "EPSG:3857" },
		func(q *SpatialRequest) { q.Policy = "stable" },
		func(q *SpatialRequest) { q.StatusID = "bad" },
		func(q *SpatialRequest) { q.EquipmentID = "" },
		func(q *SpatialRequest) { q.WeatherID = "unpaired" },
		func(q *SpatialRequest) { q.WeatherID = "weather"; q.Station = "X2" },
		func(q *SpatialRequest) { q.Radius = 0 },
		func(q *SpatialRequest) { q.Radius = 10000.01 },
		func(q *SpatialRequest) { q.Lat = math.NaN() },
		func(q *SpatialRequest) { q.Cursor = "1.changed" },
	} {
		q := base
		edit(&q)
		_, err := QuerySpatial(t.TempDir(), q)
		code(t, err, "invalid_request")
	}
	base.End = "2026-04-01T01:00:00+02:00"
	_, err := QuerySpatial(t.TempDir(), base)
	code(t, err, "outside_coverage")
}

func TestNoiseOnlySpatialReplay(t *testing.T) {
	dir := t.TempDir()
	req := prepare(t, dir, fixture.Rows)
	csv := []byte(equipment.Header + "\nA,1,C,Test,1,1,Test,1,Test,41.39,2.17,2026-01-02,,TEST\n")
	name := filepath.Join(dir, equipment.Filename)
	pin := snapshot.Pin{File: equipment.Filename, Synthetic: true, SHA256: snapshot.Hash(csv)}
	b, _ := json.Marshal(map[string]any{"access_date": "2026-02-01", "inputs": []snapshot.Pin{pin}})
	pins := filepath.Join(dir, "equipment.json")
	for f, body := range map[string][]byte{name: csv, pins: b} {
		if err := os.WriteFile(f, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := snapshot.Import(dir, pins, name, "2026-01", equipment.Adapter)
	if err != nil {
		t.Fatal(err)
	}
	// Use exactly the computed radius and then the adjacent smaller float.
	d := bicing.Run{Lat: 41.387, Lon: 2.17}.Distance(bicing.Run{Lat: 41.39, Lon: 2.17})
	q := SpatialRequest{NoiseID: req.SnapshotID, EquipmentID: s.ID, CRS: "EPSG:4326", Lat: 41.387, Lon: 2.17, Radius: d, Timezone: req.Timezone, Grain: "hour", Start: req.Start, End: req.End}
	out, err := QuerySpatial(dir, q)
	if err != nil {
		t.Fatal(err)
	}
	h := out.Rows[0]
	if h.Noise.Eligible != 1 || h.Noise.Reporting != 1 || h.Noise.Unlocated != 1 || h.Noise.Boundary != 1 || h.Noise.Levels != nil || h.Bicing != nil || h.SharedCells != nil || h.Both != nil {
		t.Fatalf("%+v %+v", h, h.Noise)
	}
	receipt, err := GetEvidence(dir, Lookup{out.EvidenceID})
	if err != nil || len(receipt.Additional) != 1 || receipt.Additional[0].ID != s.ID {
		t.Fatal(receipt, err)
	}
	for _, tool := range Tools {
		var obj any
		switch tool.Name {
		case "query_spatial":
			obj = out
		case "get_evidence":
			obj = receipt
		default:
			continue
		}
		encoded, _ := json.Marshal(obj)
		var raw any
		if err = json.Unmarshal(encoded, &raw); err != nil {
			t.Fatal(err)
		}
		schema, err := tool.Output.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = schema.Validate(raw); err != nil {
			t.Fatal(err)
		}
	}
	prefix, _, _ := strings.Cut(out.EvidenceID, ".")
	_, err = GetEvidence(dir, Lookup{prefix + ".unknown"})
	code(t, err, "evidence_unavailable")
	q.Radius = math.Nextafter(d, 0)
	smaller, err := QuerySpatial(dir, q)
	if err != nil || smaller.Rows[0].Noise.Outside != 1 || smaller.Rows[0].Noise.Reporting != 0 || smaller.EvidenceID == out.EvidenceID {
		t.Fatal(smaller, err)
	}
	q.Start, q.End = "2026-02-01T00:00:00+01:00", "2026-02-01T01:00:00+01:00"
	_, err = QuerySpatial(dir, q)
	code(t, err, "incompatible_snapshots")
	path := filepath.Join(dir, s.ID, "source.csv")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(csv, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = GetEvidence(dir, Lookup{out.EvidenceID})
	code(t, err, "digest_mismatch")
}
