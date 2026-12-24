package research

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/window"
)

func TestIsolateMappingCanaries(t *testing.T) {
	raw, file, key, plan := fixturePlan(t)
	plan.Months[0].Missing["noise"] = "venue-canary https://private.invalid/fixture"
	plan.Months[0].Missing["bicing_info"] = "unreleased-device-314"
	b, _ := json.Marshal(plan)
	if os.WriteFile(file, b, 0600) != nil {
		t.Fatal("plan")
	}
	root := t.TempDir()
	idx, e := Index(t.Context(), root, raw, file, 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	d, e := Prepare(t.Context(), root, raw, idx.ID, key, "engine-canary", 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	parent := t.TempDir()
	runKey := filepath.Join(parent, "run.key")
	if os.WriteFile(runKey, bytes.Repeat([]byte{9}, 32), 0600) != nil {
		t.Fatal("key")
	}
	export := func(name string) ViewReceipt {
		r, e := Isolate(t.Context(), root, d.ID, runKey, filepath.Join(parent, name), 690, 30)
		if e != nil || r.Rows != 30 || r.Both != 0 {
			t.Fatal(r, e)
		}
		return r
	}
	a := export("a")
	if a != export("b") {
		t.Fatal("same bytes and key must replay")
	}
	if os.WriteFile(runKey, bytes.Repeat([]byte{8}, 32), 0600) != nil || a.ID == export("c").ID {
		t.Fatal("run linkage")
	}
	path := filepath.Join(parent, "a")
	view := filepath.Join(path, "view")
	var m Mapping
	data, e := os.ReadFile(filepath.Join(path, "mapping.json"))
	if e != nil || json.Unmarshal(data, &m) != nil || window.Hash(data) != a.Private || m.Dataset != d.ID || m.View != a.ID || len(m.Hours) != 30 {
		t.Fatal(e)
	}
	reader, e := window.Open(view, a.ID)
	if e != nil {
		t.Fatal(e)
	}
	areas, e := reader.List(window.Page{Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	cell := areas.Cells[0]
	if cell.X != 0 || cell.Y != 0 || m.Areas[cell.ID].East == 0 {
		t.Fatal("geometry")
	}
	q := window.Query{Area: cell.ID, Start: 0, Limit: 31}
	r, e := reader.Read(q)
	if e != nil || len(r.Rows) != 30 || r.Next != nil || r.Rows[0].Relative != 0 || r.Rows[29].Relative != 29 || r.Rows[6].Noise.Value != nil || r.Rows[6].Bikes.Eligible != nil || r.Rows[6].Bikes.Reason != "missing_bicing_pair" {
		t.Fatal(e)
	}
	source, e := Read(t.Context(), root, Query{Request: Request{d.ID}, Month: "2024-03", Table: "panel", Limit: 1})
	if e != nil || source.Rows[0][1] != m.Hours[r.Rows[6].ID].Source || source.Rows[0][0] != m.Areas[cell.ID].Source || m.Hours[r.Rows[6].ID].UTC != "2024-02-29T23:00:00Z" {
		t.Fatal("private relink failed")
	}
	var surface bytes.Buffer
	entries, _ := os.ReadDir(view)
	for _, f := range entries {
		raw, e := os.ReadFile(filepath.Join(view, f.Name()))
		if e != nil {
			t.Fatal(e)
		}
		if strings.HasSuffix(f.Name(), ".gz") {
			z, e := gzip.NewReader(bytes.NewReader(raw))
			if e != nil {
				t.Fatal(e)
			}
			raw, e = io.ReadAll(z)
			if e != nil {
				t.Fatal(e)
			}
			z.Close()
		}
		surface.Write(raw)
	}
	json.NewEncoder(&surface).Encode(r)
	for _, s := range []string{"venue-canary", "https:", "unreleased-device", "engine-canary", d.ID, idx.ID, root, "2024-02", "2024-03", "430125", "4580125", source.Rows[0][0], source.Rows[0][1]} {
		if strings.Contains(surface.String(), s) {
			t.Fatalf("private marker exposed: %s", s)
		}
	}
	for _, bad := range []window.Query{{Area: cell.ID, Start: -1, Limit: 2}, {Area: cell.ID, Start: 30, Limit: 1}, {Area: cell.ID, Limit: 97}, {Area: "../mapping.json", Limit: 1}} {
		if _, e = reader.Read(bad); e == nil {
			t.Fatal("accepted out of range request")
		}
	}
	if _, e = Isolate(t.Context(), root, d.ID, key, path, 0, 1); e == nil {
		t.Fatal("replaced existing destination")
	}
	if _, e = window.Open(view, d.ID); e == nil {
		t.Fatal("accepted wrong digest")
	}
	block := filepath.Join(view, window.Filename(1))
	if os.Chmod(block, 0600) != nil || os.WriteFile(block, []byte("tamper"), 0600) != nil {
		t.Fatal("fixture")
	}
	if _, e = reader.Read(q); e == nil {
		t.Fatal("corrupt block returned")
	}
	if os.Remove(block) != nil || os.Symlink(filepath.Join(path, "mapping.json"), block) != nil {
		t.Fatal("symlink")
	}
	if _, e = window.Open(view, a.ID); e == nil {
		t.Fatal("symlinked block")
	}
}
func TestClosedVocabulary(t *testing.T) {
	for _, s := range []string{"0,0,0,0,,location-123,,no_reports", "0,0,0,0,0,,,no_reports|location-123", "1,1,1,1,1,,NaN,", "1,1,1,1,1,,,"} {
		if encodeMeasure(make([]byte, 24), strings.Split(s, ",")) == nil {
			t.Fatal(s)
		}
	}
}
