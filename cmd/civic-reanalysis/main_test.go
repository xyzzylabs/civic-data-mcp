package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPowerAuditInput(t *testing.T) {
	for _, s := range []string{"[]", "[{}]", "[{}]true", "[{\"month\":\"../../private\"}]", "[{\"month\":\"2025-01\",\"other\":1}]"} {
		var dst bytes.Buffer
		if e := replay(t.TempDir(), strings.NewReader(s), &dst); e == nil || dst.Len() != 0 {
			t.Fatal(s)
		}
	}
	if measurement(nil) != "" {
		t.Fatal("missing temperature")
	}
	zero := 0.0
	if measurement(&zero) != "0.00" {
		t.Fatal("lost zero rain")
	}
}
func TestHistoricalPower(t *testing.T) {
	root := os.Getenv("CIVIC_RESEARCH_POWER")
	if root == "" {
		t.Skip("set CIVIC_RESEARCH_POWER to the local monthly POWER folder")
	}
	plan, e := os.ReadFile("../../examples/research/power-2024-2025.json")
	if e != nil {
		t.Fatal(e)
	}
	var dst bytes.Buffer
	if e = replay(root, bytes.NewReader(plan), &dst); e != nil {
		t.Fatal(e)
	}
	rows, e := csv.NewReader(&dst).ReadAll()
	if e != nil || len(rows) != 17545 || rows[1][0] != "2023-12-31T23:00:00Z" || rows[len(rows)-1][0] != "2025-12-31T22:00:00Z" {
		t.Fatal("clock")
	}
	counts := map[string]int{}
	for _, v := range rows[1:] {
		if v[1] == "" || v[2] == "" {
			t.Fatal("lost observation")
		}
		counts[v[3]]++
	}
	if counts["2024-02"] != 696 || counts["2025-10"] != 745 || counts["2024-03"] != 743 {
		t.Fatal(counts)
	}
	var items []item
	if e = json.Unmarshal(plan, &items); e != nil {
		t.Fatal(e)
	}
	run := func(list []item, dir string) {
		b, _ := json.Marshal(list)
		dst.Reset()
		if replay(dir, bytes.NewReader(b), &dst) == nil || dst.Len() != 0 {
			t.Fatal("partial output or missed invalid input")
		}
	}
	run([]item{items[0], items[0]}, root)
	run([]item{items[0], items[2]}, root)
	dir := t.TempDir()
	if e = os.Symlink(filepath.Join(root, "2024-01.csv"), filepath.Join(dir, "2024-01.csv")); e != nil {
		t.Fatal(e)
	}
	run(items[:1], dir)
	items[1].Hash = strings.Repeat("0", 64)
	run(items[:2], root)
}
