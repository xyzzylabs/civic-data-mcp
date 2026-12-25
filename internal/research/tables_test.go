package research

import (
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestPanelMasksAndZero(t *testing.T) {
	var b bucket
	cols := make([]string, 8)
	check := func(reason string, want []string) {
		t.Helper()
		b.columns(cols, reason)
		if !slices.Equal(cols, want) {
			t.Fatalf("columns got %q want %q", cols, want)
		}
	}
	check("", []string{"0", "0", "0", "0", "0", "", "", "no_reports"})
	b.reset()
	b.add(Reading{Eligible: true, Flags: []string{"no_reports"}})
	check("missing_source", []string{"0", "0", "0", "1", "", "missing_source", "", "no_reports"})
	b.reset()
	b.add(Reading{Reports: 1, Fresh: 0, Flags: []string{"offline"}})
	b.add(Reading{Reports: 2, Fresh: 1, Flags: []string{"offline", "insufficient_span"}})
	check("", []string{"2", "1", "0", "0", "0", "", "", "offline|insufficient_span|no_usable_measurement"})
	b.reset()
	zero := 0.0
	b.add(Reading{Reports: 10, Fresh: 9, Eligible: true, Value: &zero})
	check("", []string{"1", "1", "1", "1", "1", "", "0", ""})
	b.add(Reading{Reports: 1, Flags: []string{"date_boundary"}})
	check("", []string{"2", "1", "1", "1", "", "equipment_date_boundary", "0", "date_boundary"})
	b.reset()
	for _, v := range []float64{62.5, 50, 53, 61.5} {
		b.add(Reading{Reports: 60, Fresh: 60, Eligible: true, Value: &v})
	}
	check("", []string{"4", "4", "4", "4", "4", "", "57.25", ""})
}

func panelFixture(t *testing.T) (*assembler, string) {
	t.Helper()
	dir := t.TempDir()
	// One site at 41.38563194, 2.168720219 is within the first two
	// circles. The third area is deliberately empty.
	g := grid{IDs: []string{"area1", "area2", "area3"}, Index: map[cell]int{{1721, 18327}: 0, {1722, 18327}: 1, {1730, 18327}: 2}}
	a := &assembler{grid: g, key: bytes.Repeat([]byte{22}, 32), tables: map[string]*table{}, cells: make([][2]bucket, len(g.IDs)), sensors: map[string]string{}, sites: map[xy]site{}}
	for _, kind := range kinds {
		tab, err := createTable(dir, 1, kind)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tab.file.Close() })
		a.tables[kind] = tab
	}
	return a, dir
}

func readPanelFixture(t *testing.T, a *assembler, dir string) map[string][][]string {
	t.Helper()
	result := map[string][][]string{}
	for _, kind := range kinds {
		tab := a.tables[kind]
		f, err := tab.finish(kind)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, tableName(1, kind)))
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Hash(data) != f.SHA || int64(len(data)) != f.Bytes || f.Kind != kind {
			t.Fatalf("invalid receipt for %s", kind)
		}
		r, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(r).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1+f.Rows || strings.Join(rows[0], ",") != headings[kind] {
			t.Fatalf("invalid CSV %s", kind)
		}
		result[kind] = rows[1:]
	}
	return result
}

func TestResearchPanelTables(t *testing.T) {
	a, dir := panelFixture(t)
	if _, err := createTable(dir, 1, "panel"); err == nil {
		t.Fatal("existing panel overwritten")
	}
	first, err := time.ParseInLocation(time.RFC3339, "2024-10-27T02:00:00+02:00", madridZone(t))
	if err != nil {
		t.Fatal(err)
	}
	var stats MonthStats
	stats.Bicing.UnknownReason = "uncertified_roster"
	zero, level := 0.0, 14.0
	firstFrame := frame{
		Noise: []Reading{
			{ID: "source_A", Eligible: true, Reports: 60, Fresh: 60, Value: &zero},
			{ID: "source_B", Eligible: true, Reports: 45, Fresh: 45, Value: &level},
			{ID: "source_C", Eligible: true, Reports: 10, Fresh: 10, Flags: []string{"insufficient_minutes"}},
			{ID: "source_D", Reports: 1, Flags: []string{"date_boundary"}},
			{ID: "source_E", Eligible: true, Flags: []string{"no_reports"}},
		},
		Bikes: []Reading{
			{ID: "source_A", Lat: 41.38563194, Lon: 2.168720219, Eligible: true, Reports: 7, Fresh: 5, Capacity: 24, FirstUnix: first.Unix(), LastUnix: first.Unix() + 1800, Value: &zero},
			{ID: "source_B", Reports: 1, Flags: []string{"no_metadata"}},
		},
	}
	for i := range firstFrame.Noise {
		firstFrame.Noise[i].Lat, firstFrame.Noise[i].Lon = 41.38563194, 2.168720219
	}
	for i, sample := range []frame{firstFrame, {}, {}} {
		if err := a.hour(&stats, first.Add(time.Duration(i)*time.Hour), 90+i, sample); err != nil {
			t.Fatal(err)
		}
	}
	if stats.BothCellHours != 2 || stats.BothUsableCellHours != 2 || stats.EmptyCellHours != 7 || stats.BothHours != 1 || stats.BothUsableHours != 1 || stats.Noise.UsableIDHours != 2 || stats.Noise.KnownActiveIDHours != 4 || stats.Bicing.UsableIDHours != 1 {
		t.Fatal(stats)
	}
	wantGaps := []Gap{{From: "2024-10-27T01:00:00Z", Until: "2024-10-27T03:00:00Z"}}
	if !slices.Equal(stats.Noise.Gaps, wantGaps) || !slices.Equal(stats.Bicing.Gaps, wantGaps) {
		t.Fatal(stats.Noise.Gaps, stats.Bicing.Gaps)
	}
	tables := readPanelFixture(t, a, dir)
	p, s, l, priv := tables["panel"], tables["sensors"], tables["links"], tables["private"]
	if len(p) != 9 || len(s) != 7 || len(l) != 2 || len(priv) != 11 {
		t.Fatal(len(p), len(s), len(l), len(priv))
	}
	if !slices.Equal(p[0][2:6], []string{"90", "7", "2", "0"}) || !slices.Equal(p[3][2:6], []string{"91", "7", "2", "1"}) || !slices.Equal(p[6][2:6], []string{"92", "7", "3", "0"}) || p[0][1] == p[3][1] || p[0][1] != p[1][1] {
		t.Fatal(p[0], p[3], p[6])
	}
	if !slices.Equal(p[0][6:14], []string{"4", "3", "2", "4", "", "equipment_date_boundary", "7", "insufficient_minutes|date_boundary|no_reports"}) ||
		!slices.Equal(p[0][14:], []string{"1", "1", "1", "1", "", "uncertified_roster", "0", ""}) ||
		!slices.Equal(p[0][6:], p[1][6:]) {
		t.Fatal(p[0], p[1])
	}
	for _, r := range p[2:] {
		if r[6] != "0" || r[12] != "" || r[13] != "no_reports" || r[14] != "0" || r[18] != "" || r[19] != "uncertified_roster" || r[20] != "" || r[21] != "no_reports" {
			t.Fatal(r)
		}
	}
	if s[0][2] == s[5][2] || s[0][3] != s[5][3] || s[5][3] != l[0][0] || s[5][3] != l[1][0] || s[6][3] != "" || s[6][7] != "" || s[5][7] != "0" || s[5][8] != "fraction" || s[5][9] != "24" || s[5][10] != "1800" {
		t.Fatal(s, l)
	}
	for _, rows := range [][][]string{p, s, l} {
		for _, row := range rows {
			text := strings.Join(row, ",")
			for _, leak := range []string{"source_", "2024-10-27", "41.38563194", "2.168720219"} {
				if strings.Contains(text, leak) {
					t.Fatalf("unexpected private field %s", leak)
				}
			}
		}
	}
	if priv[0][1] != p[0][1] || priv[0][3] != "2024-10-27T00:00:00Z" || priv[0][4] != "2024-10-27T02:00:00+02:00" || priv[1][1] != s[0][2] || priv[1][2] != "source_A" {
		t.Fatal(priv)
	}
}
func madridZone(t *testing.T) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	return zone
}
func TestResearchSpringPanel(t *testing.T) {
	a, dir := panelFixture(t)
	var m MonthStats
	at := time.Date(2025, 3, 30, 1, 0, 0, 0, madridZone(t))
	for i := range 2 {
		if err := a.hour(&m, at.Add(time.Duration(i)*time.Hour), i, frame{}); err != nil {
			t.Fatal(err)
		}
	}
	p := readPanelFixture(t, a, dir)["panel"]
	if len(p) != 6 || p[0][4] != "1" || p[3][4] != "3" || p[3][5] != "0" || m.EmptyCellHours != 6 {
		t.Fatal(p, m)
	}
}
func TestResearchPanelRejectsInconsistentFrames(t *testing.T) {
	for _, list := range [][]Reading{
		{{ID: "dup"}, {ID: "dup"}},
		{{ID: "Z"}, {ID: "A"}},
		{{ID: ""}},
		{{ID: "x", Eligible: true, Value: new(float64)}},
		{{ID: "x", Lat: 41.4, Lon: 2.1, Value: new(float64)}},
	} {
		a, _ := panelFixture(t)
		if err := a.hour(new(MonthStats), time.Unix(1, 0), 0, frame{Noise: list}); err == nil {
			t.Fatalf("invalid frame accepted: %v", list)
		}
	}
}
