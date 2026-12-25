package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
)

func syntheticPlan() plan {
	return plan{"research-partitions/v1", strings.Repeat("a", 64), strings.Repeat("b", 64), []assignment{{"2024-02", "history"}, {"2024-03", "development"}}}
}

func TestFreezePlan(t *testing.T) {
	raw, _ := json.Marshal(syntheticPlan())
	if _, e := parsePlan(raw); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{
		strings.Replace(string(raw), "2024-02", "2024-03", 1),
		strings.Replace(string(raw), "2024-02", "2024-01", 1),
		strings.Replace(string(raw), "2024-02", "2024-04", 1),
		strings.Replace(string(raw), "history", "other", 1),
		strings.Replace(string(raw), `"role"`, `"role":"candidate","role"`, 1),
		strings.Replace(string(raw), `"role"`, `"Role"`, 1),
		strings.Replace(string(raw), `"role"`, `"tag":null,"role"`, 1),
		strings.Replace(string(raw), "aaaaaaaa", "../../..", 1),
		string(raw) + " {}",
	} {
		if _, e := parsePlan([]byte(bad)); e == nil {
			t.Error("accepted invalid plan", bad)
		}
	}
}

func TestFreezeRepeatedHours(t *testing.T) {
	start, end, e := snapshot.Month("2025-10", zone)
	if e != nil {
		t.Fatal(e)
	}
	s := research.Stats{Channel: research.Channel{Occupied: 743}, Gaps: []research.Gap{{From: "2025-10-26T00:00:00Z", Until: "2025-10-26T02:00:00Z"}}}
	if n, e := gapHours(s, start, end); n != 2 || e != nil {
		t.Fatal(n, e)
	}
	for _, g := range []research.Gap{
		{From: "2025-10-26T00:30:00Z", Until: "2025-10-26T02:30:00Z"},
		{From: "2025-10-26T00:00:00Z", Until: "2025-10-26T00:00:00Z"},
		{From: "2025-10-31T22:00:00Z", Until: "2025-11-01T00:00:00Z"},
		{From: "2025-10-26T00:00:00Z", Until: "2025-10-26T01:00:00Z"},
	} {
		s.Gaps[0] = g
		if _, e = gapHours(s, start, end); e == nil {
			t.Error("accepted invalid gap", g)
		}
	}
	s.Gaps = append(s.Gaps, s.Gaps[0])
	if _, e = gapHours(s, start, end); e == nil {
		t.Fatal("overlapping gaps")
	}
}

func TestFreezeMissingMonthAndIdentity(t *testing.T) {
	p := syntheticPlan()
	data := research.Dataset{ID: p.Dataset, Cells: 1, Hours: 1439, CellHours: 1439}
	table := map[string]research.QualityPeriod{"all": {Hours: 1439}}
	for i, n := range []int{696, 743} {
		key := p.Months[i].Month
		start, end, _ := snapshot.Month(key, zone)
		m := research.MonthStats{Month: key, Hours: n, CellHours: n, Files: []research.File{{Kind: "panel", Rows: n}}}
		m.Noise.Occupied = n
		m.Bicing.Gaps = []research.Gap{{From: start.UTC().Format("2006-01-02T15:04:05Z"), Until: end.UTC().Format("2006-01-02T15:04:05Z")}}
		m.Missing = map[string]string{"bicing_status": "absent", "bicing_info": "absent"}
		data.Months = append(data.Months, m)
		table[key] = research.QualityPeriod{Period: key, Hours: n, Events: n, Districts: []research.QualityDistrict{{Cells: 1, CellHours: n}}}
	}
	id := p.Dataset
	q := func(name string) (research.QualityResult, error) {
		return research.QualityResult{ID: p.Quality, QualityIDs: research.QualityIDs{Dataset: id}, QualityPeriod: table[name]}, nil
	}
	f, e := assemble(p, "pin", data, q)
	if e != nil || len(f.Roles) != 2 || f.Months[1].From != 696 || f.Months[1].Hours != 743 || f.Months[1].Missing["bicing_info"] != "absent" || f.BikeGap != 1439 || f.Events != 1439 || f.Joint != 0 {
		t.Fatal(f, e)
	}
	partial := p
	partial.Months = partial.Months[:1]
	if _, e = assemble(partial, "pin", data, q); e == nil {
		t.Fatal("truncated release")
	}
	id = "incorrect"
	if _, e = assemble(p, "pin", data, q); e == nil {
		t.Fatal("cross-edition join")
	}
	id = p.Dataset
	table["2024-03"].Districts[0].Both = 1
	if _, e = assemble(p, "pin", data, q); e == nil {
		t.Fatal("unreconciled district support")
	}
}

func TestFreezeDetachedPin(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "audit")
	f := freeze{Schema: "research-freeze/v1", Plan: "original"}
	raw, e := persist(dir, "", f)
	if e != nil {
		t.Fatal(e)
	}
	var got receipt
	if e = json.Unmarshal(raw, &got); e != nil {
		t.Fatal(e)
	}
	if _, e = persist(dir, "", f); e == nil {
		t.Fatal("overwrote a release")
	}
	if b, e := persist(dir, got.ID, f); e != nil || !bytes.Equal(b, raw) {
		t.Fatal(e)
	}
	changed := f
	changed.Plan = "changed"
	if _, e = persist(dir, got.ID, changed); e == nil {
		t.Fatal("accepted changed assignment")
	}
	marker := filepath.Join(dir, "extra")
	if e = os.WriteFile(marker, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = persist(dir, got.ID, f); e == nil {
		t.Fatal("extra file")
	}
	if e = os.Remove(marker); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "freeze.json")
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = persist(dir, got.ID, f); e == nil {
		t.Fatal("tampered manifest")
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(filepath.Join(dir, "receipt.json"), path); e != nil {
		t.Fatal(e)
	}
	if _, e = read(path, 1024); e == nil {
		t.Fatal("symlink accepted")
	}
}

func TestFreezeBarcelona(t *testing.T) {
	store, q := os.Getenv("CIVIC_RESEARCH_STORE"), os.Getenv("CIVIC_QUALITY_STORE")
	path, pin := os.Getenv("CIVIC_PARTITIONS"), os.Getenv("CIVIC_FREEZE_SHA256")
	if path == "" && pin == "" {
		t.Skip("supply a private CIVIC_PARTITIONS path and detached CIVIC_FREEZE_SHA256")
	}
	if path == "" || !snapshot.DigestPattern.MatchString(pin) || store == "" || q == "" {
		t.Fatal("expected the P0 store, P1 report, private plan and detached freeze digest")
	}
	args := []string{"-store", store, "-quality-store", q, "-plan", path}
	dir := filepath.Join(t.TempDir(), "freeze")
	receipt, e := run(append(args, "-out", dir))
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(dir, "freeze.json"))
	if e != nil || snapshot.Hash(b) != pin {
		t.Fatal("different freeze digest", e)
	}
	raw, e := read(path, 64<<10)
	if e != nil {
		t.Fatal(e)
	}
	p, e := parsePlan(raw)
	var f freeze
	if e != nil || json.Unmarshal(b, &f) != nil || len(f.Months) != len(p.Months) || f.Rows != f.Hours*f.Cells {
		t.Fatal("incorrect freeze shape")
	}
	offset := 0
	for i, m := range f.Months {
		if m.assignment != p.Months[i] || m.From != offset {
			t.Fatalf("incorrect assignment or offset at index %d", i)
		}
		offset += m.Hours
	}
	if offset != f.Hours {
		t.Fatal("inconsistent elapsed hours")
	}
	before, e := run(append(args, "-verify", dir, "-freeze-sha256", pin))
	if e != nil || !bytes.Equal(receipt, before) {
		t.Fatal("verification failed", e)
	}
}
