package research

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/equipment"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/noise"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestResearchNoiseArchive(t *testing.T) {
	raw := os.Getenv("CIVIC_RESEARCH_RAW")
	if raw == "" {
		t.Skip("set CIVIC_RESEARCH_RAW to a verified directory with the two April noise ZIPs and equipment register")
	}
	// Independent Python reference over both source files. Group by UTC
	// minute and installation, exclude contradictory levels and register
	// endpoints. statistics.median used 60 first-hour rows for ID 496.
	for _, tc := range []struct {
		month                    string
		rows, ids, idHours       int
		fresh, conflicts, usable int
		firstMedian              float64
	}{
		{"2024-04", 6457453, 158, 108050, 6457069, 154, 107551, 65.45},
		{"2025-04", 7434634, 188, 124259, 7433954, 137, 123670, 63.1},
	} {
		start, end, err := noise.Month(tc.month)
		if err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(raw, start.Format("2006_01")+"Abr_XarxaSoroll_EqMonitor_Dades_1Min.zip")
		ch, err := Noise(t.Context(), f, filepath.Join(raw, equipment.Filename), start, end)
		if err != nil {
			t.Fatal(err)
		}
		if ch.Rows != tc.rows || ch.IDs != tc.ids || ch.IDHours != tc.idHours || ch.Occupied != 720 {
			t.Fatalf("%s wrong numeric coverage %d %d %d %d", tc.month, ch.Rows, ch.IDs, ch.IDHours, ch.Occupied)
		}
		i := slices.IndexFunc(ch.Hours[0], func(r Reading) bool { return r.ID == "496" })
		if i < 0 || ch.Hours[0][i].Fresh != 60 || ch.Hours[0][i].Value == nil || math.Abs(*ch.Hours[0][i].Value-tc.firstMedian) > 1e-10 {
			t.Fatalf("%s first-hour median mismatch", tc.month)
		}
		n := 0
		for _, hour := range ch.Hours {
			for _, r := range hour {
				if r.Value != nil {
					if !r.Eligible || r.Fresh < 45 || r.Fresh > 60 {
						t.Fatal(r)
					}
					n++
				}
			}
		}
		if ch.FreshRows != tc.fresh || ch.Excluded["conflicting_minutes"] != tc.conflicts || n != tc.usable {
			t.Fatalf("%s got %d distinct minutes, %d conflicts and %d usable ID-hours", tc.month, ch.FreshRows, ch.Excluded["conflicting_minutes"], n)
		}
		t.Log(tc.month, ch.Rows, ch.IDs, ch.IDHours, ch.FreshRows, ch.FreshIDHours, ch.Excluded, ch.UnknownReason, n)
	}
}

func makeNoiseZip(t *testing.T, name string, lines []string) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "fixture.zip")
	f, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(w, noise.Header+"\n"+strings.Join(lines, "\n")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return filename
}

func makeNoiseLine(at time.Time, id, val string) string {
	return at.UTC().Format(time.RFC3339) + "," + at.Format(time.RFC3339) + "," + id + "," + val
}

func TestResearchNoise(t *testing.T) {
	// Two local 02:00 hours on the day the clocks go back.
	start, end, err := noise.Month("2024-10")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2024, 10, 27, 0, 0, 0, 0, time.UTC).In(start.Location())
	i := int(base.Sub(start) / time.Hour)
	lines := []string{}
	for n := range 46 {
		stamp := base.Add(time.Duration(n) * time.Minute)
		lines = append(lines, makeNoiseLine(stamp, "A", fmt.Sprint(n)), makeNoiseLine(stamp.Add(time.Hour), "A", fmt.Sprint(n+100)))
		if n < 44 {
			lines = append(lines, makeNoiseLine(stamp, "B", "42"))
		}
	}
	lines = append(lines, makeNoiseLine(base.Add(time.Second), "A", "0.0"), makeNoiseLine(base.Add(time.Minute), "A", "2.0"), makeNoiseLine(base, "A", "NaN"), makeNoiseLine(base, "A", "NA"), makeNoiseLine(base, "", "21"), makeNoiseLine(end, "X", "22"))
	file := filepath.Join(t.TempDir(), equipment.Filename)
	if err := os.WriteFile(file, []byte(equipment.Header+"\n"+
		"A,,,,,,,,,41.4,2.1,2024-09-01,2024-10-28,\n"+
		"B,,,,,,,,,41.4,2.1,2024-09-01,,\n"+
		"C,,,,,,,,,41.4,2.1,2024-10-27,,\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f := makeNoiseZip(t, "2024_10Oct_XarxaSoroll_EqMonitor_Dades_1Min.csv", lines)
		ch, err := Noise(t.Context(), f, file, start, end)
		if err != nil {
			t.Fatal(err)
		}
		if len(ch.Hours) != 745 || ch.Rows != 138 || ch.IDHours != 3 || ch.Occupied != 2 || ch.FreshRows != 135 || ch.IDs != 2 {
			t.Fatal(ch.Rows, ch.IDHours, ch.Occupied, ch.FreshRows, ch.IDs)
		}
		a, b, c := ch.Hours[i][0], ch.Hours[i][1], ch.Hours[i][2]
		later := ch.Hours[i+1][0]
		if a.ID != "A" || a.Fresh != 45 || a.Value == nil || *a.Value != 23 || !slices.Contains(a.Flags, "conflicting_minutes") || later.Value == nil || *later.Value != 122.5 {
			t.Fatal(a, later)
		}
		if b.Value != nil || b.Fresh != 44 || !b.Eligible || c.Eligible || !slices.Contains(c.Flags, "date_boundary") {
			t.Fatal(b, c)
		}
		if ch.Hours[i+1][1].Reports != 0 || !ch.Hours[i+1][1].Eligible || len(ch.Hours[i+49]) != 2 {
			t.Fatal("roster or exclusions changed")
		}
		for key, want := range map[string]int{"missing_value_rows": 1, "invalid_value_rows": 1, "unkeyed_rows": 1, "outside_month_rows": 1, "extra_minute_rows": 2, "conflicting_minutes": 1, "insufficient_minute_id_hours": 1} {
			if ch.Excluded[key] != want {
				t.Fatal(ch.Excluded)
			}
		}
		slices.Reverse(lines)
	}
}

func TestResearchNoiseFailures(t *testing.T) {
	start, end, err := noise.Month("2024-03")
	if err != nil {
		t.Fatal(err)
	}
	member := "2024_03Mar_XarxaSoroll_EqMonitor_Dades_1Min.csv"
	good := makeNoiseLine(start, "A", "57")
	for _, test := range []struct{ name, line, code string }{
		{"../" + member, good, "unsupported_edition"},
		{"2024_04Abr_XarxaSoroll_EqMonitor_Dades_1Min.csv", good, "unsupported_edition"},
		{member, makeNoiseLine(end, "A", "34"), "outside_coverage"},
		{member, strings.Replace(good, "+01:00", "+02:00", 1), "schema_changed"},
		{member, strings.Repeat("x", 8192), "unsupported_format"},
		{member, "invalid,row", "schema_changed"},
	} {
		zipPath := makeNoiseZip(t, test.name, []string{test.line})
		_, err := Noise(t.Context(), zipPath, "", start, end)
		var e *snapshot.Error
		if !errors.As(err, &e) || e.Code != test.code {
			t.Fatalf("expected %s, got %v", test.code, err)
		}
	}
	zipPath := makeNoiseZip(t, member, []string{good})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Noise(ctx, zipPath, "", start, end); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	ch, err := Noise(t.Context(), zipPath, "", start, end)
	if err != nil || len(ch.Hours) != 743 || ch.UnknownReason == "" || ch.IDHours != 1 || ch.Hours[0][0].Eligible || ch.Hours[0][0].Value != nil {
		t.Fatal(err, ch.UnknownReason)
	}
	register := filepath.Join(t.TempDir(), equipment.Filename)
	if err := os.WriteFile(register, []byte(equipment.Header+"\n"+
		"A,,,,,,,,,41.4,2.1,2024-01-01,2024-03-15,\n"+
		"A,,,,,,,,,41.5,2.2,2024-03-15,,\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = Noise(t.Context(), zipPath, register, start, end)
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != "ambiguous_edition" {
		t.Fatalf("ambiguous overlapping locations returned %v", err)
	}
}
