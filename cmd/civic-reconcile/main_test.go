package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

func save(t *testing.T, path string, b []byte) string {
	t.Helper()
	if _, e := os.Lstat(path); e == nil {
		if e = os.Chmod(path, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	return snapshot.Hash(b)
}
func raw(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

// Two squares, no sensor publications, and a release that includes both
// occurrences of the October repeated hour and crosses into November.
func fixture(t *testing.T) (options, summary) {
	t.Helper()
	dir := t.TempDir()
	input := func(name string, b []byte) research.Input {
		return research.Input{File: name, Bytes: int64(len(b)), SHA: save(t, filepath.Join(dir, name), b), AccessDate: "2026-01-01", URL: "https://opendata-ajuntament.barcelona.cat/a", Catalogue: "https://example.invalid/"}
	}
	var polygons []map[string]string
	for i := 1; i <= 10; i++ {
		x := 430010 + 30*i
		wkt := fmt.Sprintf("POLYGON ((%d 4580010, %d 4580010, %d 4580015, %d 4580010))", x, x+5, x, x)
		polygons = append(polygons, map[string]string{"Codi_Districte": fmt.Sprintf("%02d", i), "geometria_etrs89": wkt})
	}
	p := research.Plan{Schema: research.Schema, Boundary: input("BarcelonaCiutat_Districtes.json", raw(t, polygons)), Register: input("XarxaSoroll_EquipsMonitor_Soroll.csv", []byte("absent"))}
	for _, name := range []string{"2024-10", "2024-11"} {
		p.Months = append(p.Months, research.Month{Name: name, Missing: map[string]string{"noise": "gap", "bicing_status": "gap", "bicing_info": "gap"}})
	}
	save(t, filepath.Join(dir, "plan.json"), raw(t, p))
	k := filepath.Join(dir, "key")
	save(t, k, bytes.Repeat([]byte{1}, 32))
	ctx := t.Context()
	idx, e := research.Index(ctx, dir, dir, filepath.Join(dir, "plan.json"), 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	d, e := research.Prepare(ctx, dir, dir, idx.ID, k, research.PanelVersion, 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	o := options{store: dir, dataset: d.ID, run: filepath.Join(dir, "run"), summary: filepath.Join(dir, "client.json"), from: 624, hours: 125}
	save(t, k, bytes.Repeat([]byte{2}, 32))
	release, e := research.Isolate(ctx, dir, d.ID, k, o.run, o.from, o.hours)
	if e != nil || release.Cells != 2 {
		t.Fatal(release, e)
	}
	o.receipt = snapshot.Hash(raw(t, release))
	rd, e := window.Open(filepath.Join(o.run, "view"), release.ID)
	if e != nil {
		t.Fatal(e)
	}
	cells, e := rd.List(window.Page{Limit: 2})
	if e != nil {
		t.Fatal(e)
	}
	client := summary{Schema: "civic-rehearsal/v1", Areas: 2, Hours: o.hours, Rows: 250, NoiseMasked: 250, BikesMasked: 250, Empty: 250, FirstArea: cells.Cells[0].ID, LastArea: cells.Cells[1].ID}
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	for _, c := range cells.Cells {
		if enc.Encode(c) != nil {
			t.Fatal("cell")
		}
		for i := range o.hours {
			res, e := rd.Read(window.Query{Area: c.ID, Start: i, Limit: 1})
			if e != nil {
				t.Fatal(e)
			}
			row := res.Rows[0]
			if i == 0 {
				client.FirstHour = row.ID
			}
			if i == o.hours-1 {
				client.LastHour = row.ID
			}
			if i == 3 && (row.Fold != 1 || row.Hour != 2) {
				t.Fatal("fixture clock")
			}
			if enc.Encode(row) != nil {
				t.Fatal("row")
			}
		}
	}
	client.Measurements = hex.EncodeToString(hash.Sum(nil))
	o.pin = save(t, o.summary, append(raw(t, client), '\n'))
	return o, client
}

func TestReconcileDSTAndTampering(t *testing.T) {
	o, c := fixture(t)
	res, e := verify(t.Context(), o)
	if e != nil || res.Rows != 250 || res.Both != 0 || res.Status != "verified" || res.Start != "2024-10-26T22:00:00Z" || res.End != "2024-11-01T03:00:00Z" {
		t.Fatal(res, e)
	}
	reject := func(bad options) {
		t.Helper()
		if _, e := verify(t.Context(), bad); e == nil {
			t.Fatal("unexpected success")
		}
	}
	for _, mutate := range []func(*options){
		func(x *options) { x.from++ }, func(x *options) { x.hours++ }, func(x *options) { x.pin = x.receipt }, func(x *options) { x.receipt = x.dataset }, func(x *options) { x.hours = 2_000_001 },
	} {
		bad := o
		mutate(&bad)
		reject(bad)
	}
	// A new valid pin for an incorrect client summary must fail before relinking.
	bad := o
	c.Empty--
	bad.pin = save(t, o.summary, raw(t, c))
	if _, e := verify(t.Context(), bad); e != viewMismatch {
		t.Fatal(e)
	}
	c.Empty++
	bad.pin = save(t, o.summary, bytes.Replace(raw(t, c), []byte(`"both_usable":0,`), nil, 1))
	reject(bad)
	bad.pin = save(t, o.summary, bytes.Replace(raw(t, c), []byte(`"both_usable":0,`), []byte(`"both_usable":0,"both_usable":0,`), 1))
	reject(bad)
	c.Measurements = strings.Repeat("0", 64)
	bad.pin = save(t, o.summary, raw(t, c))
	reject(bad)
	c.Measurements = res.Measurements
	if save(t, o.summary, append(raw(t, c), '\n')) != o.pin {
		t.Fatal("summary")
	}
	// Change geometry even while replacing the pins on the mapping and receipt.
	var links research.Mapping
	var receipt research.ViewReceipt
	mp, rp := filepath.Join(o.run, "mapping.json"), filepath.Join(o.run, "receipt.json")
	if !readPinned(mp, res.Mapping, 8<<20, &links) || !readPinned(rp, o.receipt, 4096, &receipt) {
		t.Fatal("fixture")
	}
	for id, a := range links.Areas {
		a.East += 250
		links.Areas[id] = a
	}
	receipt.Private = save(t, mp, raw(t, links))
	bad = o
	bad.receipt = save(t, rp, raw(t, receipt))
	if _, e := verify(t.Context(), bad); e != sourceMismatch {
		t.Fatal(e)
	}
}

func TestMeasureFields(t *testing.T) {
	zero, n := 0.0, uint16(1)
	m := window.Measure{Reporting: 1, Fresh: 1, Usable: 1, Active: 1, Eligible: &n, Flags: []string{"moved", "offline"}, Value: &zero}
	a := fields(m)
	b := [8]string{"1", "1", "1", "1", "1", "", "0", "offline|moved"}
	if fingerprint(a, b) != fingerprint(b, a) {
		t.Fatal("changed only flag order")
	}
	for i := range a {
		c := a
		c[i] += "x"
		if fingerprint(c, b) == fingerprint(a, b) {
			t.Fatalf("missed column %d", i)
		}
	}
	m.Value = nil
	if fields(m)[6] != "" || a[6] != "0" {
		t.Fatal("null versus zero")
	}
}

func TestPinnedShapes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipt")
	pin := save(t, path, []byte(`{"zero":0}`))
	var obj struct {
		Zero int `json:"zero"`
	}
	if !readPinned(path, pin, 4096, &obj) || readPinned(path, pin, 2, &obj) {
		t.Fatal("size bounds")
	}
	sym := path + ".link"
	if e := os.Symlink(path, sym); e != nil || readPinned(sym, pin, 4096, &obj) {
		t.Fatal("symlink")
	}
}
