package research

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Opt-in offline regression against the two development months only.
func TestResearchBicingReference(t *testing.T) {
	root := os.Getenv("CIVIC_RESEARCH_RAW")
	if root == "" {
		t.Skip("set CIVIC_RESEARCH_RAW to the pinned Barcelona archive directory")
	}
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct{ year, rows, ids, idHours int }{{2025, 4421203, 515, 370212}, {2024, 4388379, 511, 366350}} {
		start := time.Date(q.year, 4, 1, 0, 0, 0, 0, loc)
		file := filepath.Join(root, fmt.Sprintf("%d_04_Abril_BicingNou_", q.year))
		c, err := Bikes(t.Context(), file+"ESTACIONS.7z", file+"INFORMACIO.7z", start, start.AddDate(0, 1, 0))
		if err != nil {
			t.Fatal(q.year, err)
		}
		if c.Rows != q.rows || c.IDs != q.ids || c.IDHours != q.idHours || c.Occupied != 720 {
			t.Fatalf("%d: rows=%d ids=%d id_hours=%d occupied=%d", q.year, c.Rows, c.IDs, c.IDHours, c.Occupied)
		}
		if q.year == 2025 && (c.FreshRows != 4376742 || c.FreshIDHours != 367430 || c.Excluded["status_outside_month"] != 2056 || c.Excluded["status_unkeyed"] != 1) {
			t.Fatalf("fresh=%d hours=%d exclusions=%v", c.FreshRows, c.FreshIDHours, c.Excluded)
		}
		// Independently checked on the first local hour with Python csv.
		// Station 1 had 46 docks, with 18 to 20 available bikes in
		// April 2024 and 24 to 28 in April 2025.
		delta := 2.0
		if q.year == 2025 {
			delta = 4
		}
		first := c.Hours[0][0]
		if first.ID != "1" || first.Capacity != 46 || first.Value == nil || *first.Value != delta/46 {
			t.Fatalf("first hour: %+v", first)
		}
		good := 0
		for _, hour := range c.Hours {
			for _, r := range hour {
				if r.Value == nil {
					continue
				}
				if !r.Eligible || r.Fresh < 2 || r.LastUnix-r.FirstUnix < 1800 || r.Capacity <= 0 || *r.Value < 0 || *r.Value > 1 {
					t.Fatalf("bad reading %+v", r)
				}
				good++
			}
		}
		t.Logf("%d: %d valid, %d fresh station hours, %v", q.year, good, c.FreshIDHours, c.Excluded)
		if good == 0 {
			t.Fatal("no usable hours")
		}
	}
}

func TestResearchBicingHour(t *testing.T) {
	station := bikeStation{sites: []bikeSite{{41.4, 2.1, 10}, {41.4, 2.1, 20}, {41.5, 2.1, 10}, {41.4, 2.1, 0}}}
	ticks := []uint32{3600, 4500, 5400}
	samples := []bikePoll{{3600, 2700, 0, true}, {4500, 4500, 2, true}, {5400, 5400, 5, true}}
	read := func(polls []bikePoll, meta []int) Reading {
		t.Helper()
		r, ok := station.hour("1", polls, ticks, meta, map[string]int{})
		if !ok {
			t.Fatal("missing station")
		}
		return r
	}
	meta := []int{1, 1, 1}
	r := read(samples, meta)
	if r.Value == nil || *r.Value != 0.5 || r.Fresh != 3 || r.FirstUnix != 3600 || r.LastUnix != 5400 || !r.Eligible {
		t.Fatal(r)
	}
	r = read(append(slices.Clone(samples), samples[2]), meta)
	if r.Value == nil || *r.Value != 0.5 || r.Fresh != 4 {
		t.Fatal(r)
	}
	zero := slices.Clone(samples)
	zero[2].stock = 0
	if r = read(zero, meta); r.Value == nil || *r.Value != 0 {
		t.Fatal("valid zero", r)
	}
	for _, q := range []struct {
		name string
		meta []int
	}{
		{"ambiguous_metadata", []int{1, -1, 1}},
		{"invalid_capacity", []int{4, 4, 4}},
		{"capacity_changed", []int{1, 2, 1}},
		{"moved", []int{1, 3, 1}},
		{"no_asof_metadata", []int{1, 0, 1}},
		{"no_metadata", []int{0, 0, 0}},
	} {
		r := read(samples, q.meta)
		if r.Value != nil || !slices.Contains(r.Flags, q.name) {
			t.Errorf("%s: %+v", q.name, r)
		}
	}
	for _, q := range []struct {
		name  string
		polls []bikePoll
	}{
		{"no_reports", nil},
		{"insufficient_span", samples[:2]},
		{"insufficient_span", []bikePoll{{3600, 3600, 0, true}, samples[1], {5400, 5399, 5, true}}},
		{"outage", []bikePoll{samples[0], samples[2]}},
		{"unusable_report_time", []bikePoll{{3600, 2699, 0, true}, samples[1], samples[2]}},
		{"unusable_report_time", []bikePoll{samples[0], {4500, 4501, 1, true}, samples[2]}},
		{"offline", []bikePoll{samples[0], {4500, 4500, 1, false}, samples[2]}},
		{"invalid_stock", []bikePoll{samples[0], {4500, 4500, -1, true}, samples[2]}},
		{"invalid_stock", []bikePoll{samples[0], {4500, 4500, 11, true}, samples[2]}},
		{"conflicting_report", []bikePoll{samples[0], samples[1], {5400, 4500, 8, true}}},
		{"conflicting_update", append(slices.Clone(samples), bikePoll{5400, 5400, 8, true})},
	} {
		r := read(q.polls, meta)
		if r.Value != nil || !slices.Contains(r.Flags, q.name) {
			t.Errorf("%s: %+v", q.name, r)
		}
	}
}

// Exercise the byte-template optimization on quoted metadata containing
// commas, a changed suffix and a malformed timestamp of unchanged width.
func TestResearchBicingCSV(t *testing.T) {
	const header = "station_id,name,lat,lon,capacity,last_updated,ttl\n"
	const row = "1,\"Carrer, 1\",41.3,2.1,20,1700000000,1\n"
	mk := func() *bikeMonth {
		return &bikeMonth{1700000000, 1700003600, map[string]*bikeStation{}, map[uint32]bool{}, map[string]int{}}
	}
	m := mk()
	data := header + row + strings.Replace(row, "1700000000", "1700000010", 1) + strings.Replace(row, "20,1700000000,1", "21,1700000020,0", 1) + strings.Replace(row, "1700000000", "1700003600", 1)
	if err := m.scan(t.Context(), strings.NewReader(data), true); err != nil {
		t.Fatal(err)
	}
	station := m.stations["1"]
	if len(station.metadata) != 3 || len(station.sites) != 2 || station.sites[1].capacity != 21 || station.metadata[1].at != 1700000010 || m.excluded["info_outside_month"] != 1 {
		t.Fatal(station)
	}
	for _, invalid := range []string{
		strings.Replace(header, "ttl", "lat", 1) + row,
		strings.Replace(header, "capacity", "other", 1) + row,
		header + row + strings.Replace(row, "1700000000", "170000000x", 1),
		header + row + strings.Replace(row, "1700000000", "1700,00000", 1),
		header + row + strings.Replace(row, ",1\n", ",1,extra\n", 1),
		header + row + strings.Replace(row, "Carrer", "\xff", 1),
	} {
		if err := mk().scan(t.Context(), strings.NewReader(invalid), true); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
}

func TestResearchBicingArchive(t *testing.T) {
	bin, err := exec.LookPath("bsdtar")
	if err != nil {
		t.Skip("requires bsdtar with 7z support")
	}
	dir := t.TempDir()
	write := func(name string, body string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name+".csv"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), bin, "-cf", name+".7z", "--format=7zip", "--options", "7zip:compression=copy", "--", name+".csv")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return filepath.Join(dir, name+".7z")
	}
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2024, 10, 27, 0, 0, 0, 0, time.UTC).In(loc)
	end := start.Add(2 * time.Hour)
	info := "station_id,name,lat,lon,capacity,last_updated\n"
	status := "last_reported,status,station_id,num_bikes_available,last_updated\n"
	for h := 1; h >= 0; h-- {
		// Reversed input order and a repeated civil hour exercise UTC
		// membership and historical position and capacity resolution.
		for _, s := range []int{1800, 900, 0} {
			ts := start.Unix() + int64(h*3600+s)
			info += fmt.Sprintf("1,\"Carrer, 1\",41.3,2.%d,%d,%d\n", h+1, 10*(h+1), ts)
			info += fmt.Sprintf("2,Other,41.4,2.3,30,%d\n", ts)
			status += fmt.Sprintf("%d,IN_SERVICE,1,%d,%d\n", ts, s/900, ts)
		}
	}
	status += fmt.Sprintf("%d,IN_SERVICE,1,8,%d\n", end.Unix(), end.Unix())
	s, i := write("status", status), write("info", info)
	c, err := Bikes(t.Context(), s, i, start, end)
	if err != nil {
		t.Fatal(err)
	}
	if c.Rows != 6 || c.IDHours != 2 || c.IDs != 1 || c.Excluded["status_outside_month"] != 1 || c.UnknownReason == "" || len(c.Hours) != 2 {
		t.Fatal(c)
	}
	for h, hour := range c.Hours {
		if len(hour) != 2 || hour[1].Eligible || !slices.Contains(hour[1].Flags, "activity_unknown") || hour[1].Reports != 0 || hour[1].Value != nil {
			t.Fatal(hour)
		}
		r := hour[0]
		if r.ID != "1" || r.Value == nil || *r.Value != 2/float64(10*(h+1)) || r.Lon != []float64{2.1, 2.2}[h] {
			t.Fatal(r)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Bikes(ctx, s, i, start, end); err != context.Canceled {
		t.Fatal(err)
	}
}
