package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// The command receives annual publisher snapshots only. Exercise the
// underlying parser separately with a generated fixture and no network.
func TestMonthlyWeather(t *testing.T) {
	start, end, err := snapshot.Month("2024-10", weather.PortAdapter.Zone)
	if err != nil {
		t.Fatal(err)
	}
	m, err := weather.PortAdapter.Describe(snapshot.Pin{File: "2024" + weather.PortSuffix, Synthetic: true}, start)
	if err != nil {
		t.Fatal(err)
	}
	// Two consecutive elapsed hours both start at 02:00 Madrid.
	repeat := time.Date(2024, 10, 27, 0, 0, 0, 0, time.UTC)
	rows := m.Columns + "\n"
	add := func(at time.Time, temp, rain string) {
		rows += fmt.Sprintf("%s,1,1,1,1,1,1,%s,1,1,%s\n", at.UTC().Format(time.DateTime), temp, rain)
	}
	for i := range 12 {
		temp, rain := "20", "0"
		if i == 0 {
			temp = "NA"
		}
		if i == 11 {
			rain = "1.5"
		}
		add(repeat.Add(time.Duration(i+1)*10*time.Minute), temp, rain)
	}
	// Month end belongs to October, whereas the next ten minutes are excluded.
	for i := range 6 {
		add(end.Add(-time.Duration(i)*10*time.Minute), "21", "0")
	}
	add(end.Add(11*time.Minute), "22", "1")
	name := filepath.Join(t.TempDir(), "raw.csv")
	if err := os.WriteFile(name, []byte(rows), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m.Bytes = int64(len(rows))
	m.Input.SHA256 = snapshot.Hash([]byte(rows))
	if err := checkFile(f, m); err != nil {
		t.Fatal(err)
	}
	m.Input.SHA256 = snapshot.Hash([]byte(rows + "x"))
	if err := checkFile(f, m); err == nil {
		t.Fatal("unverified file accepted")
	}
	for _, tc := range []struct {
		name, state string
		counts      *availability
	}{
		{"2024-09", "outside_coverage", &availability{}},
		{"2024-10", "measured", &availability{Temperature: 2, Rain: 3, Complete: 2, Wet: 1, Dry: 2}},
		{"2024-11", "schema_changed", nil},
	} {
		got := month{Name: tc.name}
		if err := scanMonth(f, m, &got); err != nil {
			t.Fatal(err)
		}
		if got.State != tc.state || (got.Coverage == nil) != (tc.counts == nil) || tc.counts != nil && *got.Coverage != *tc.counts {
			t.Fatalf("%s: wrong result %s %+v", tc.name, got.State, got.Coverage)
		}
	}
}
func TestWeatherAuditInvalidRequests(t *testing.T) {
	for _, r := range [][2]int{{2024, 2023}, {1999, 2024}, {2024, 2044}} {
		if _, err := audit(t.TempDir(), r[0], r[1], []string{"test"}); err == nil {
			t.Fatal("invalid year range", r)
		}
	}
	if _, err := audit(t.TempDir(), 2024, 2025, nil); err == nil {
		t.Fatal("missing input accepted")
	}
	if _, err := audit(t.TempDir(), 2024, 2025, []string{"../file"}); err == nil {
		t.Fatal("bad ID accepted")
	}
}
func TestDispensariAnnualReference(t *testing.T) {
	root, id := os.Getenv("CIVIC_STORE"), os.Getenv("CIVIC_PORT_ID")
	if root == "" || id == "" {
		t.Skip("set CIVIC_STORE and CIVIC_PORT_ID for the 2025 Dispensari reference")
	}
	out, err := audit(root, 2024, 2025, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Months) != 24 || out.Months[0].State != "missing_snapshot" || out.Months[0].Coverage != nil || out.Months[12].State != "outside_coverage" || out.Months[13].State != "schema_changed" || out.Months[13].Coverage != nil {
		t.Fatal("missing and rejected months changed")
	}
	for i, n := range []int{743, 720, 744, 720, 744, 743, 720, 745, 720, 743} {
		row := out.Months[i+14]
		if row.Coverage == nil || row.Coverage.Complete != n || row.Coverage.Dry+row.Coverage.Wet != n {
			t.Fatal(row.Name, row.Coverage)
		}
	}
}
