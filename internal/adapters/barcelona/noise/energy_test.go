package noise

import (
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/fixture"
)

func TestEquivalentDB(t *testing.T) {
	if !math.IsNaN(EquivalentDB(nil)) {
		t.Fatal("an empty period has no equivalent level")
	}
	for _, tc := range []struct {
		levels []float64
		want   float64
	}{
		{[]float64{0, 0}, 0},
		{[]float64{0, 10}, 10 * math.Log10(5.5)},
		{[]float64{35, 35, 35}, 35},
		{[]float64{-5000, -5000}, -5000},
		{[]float64{-5000, 5000}, 5000 - 10*math.Log10(2)},
	} {
		got := EquivalentDB(tc.levels)
		if math.IsNaN(got) || math.Abs(got-tc.want) > 1e-10 {
			t.Fatalf("levels %v: got %g, want %g", tc.levels, got, tc.want)
		}
	}
}

func energyRow(t time.Time, id, value string) string {
	return t.UTC().Format(time.RFC3339) + "," + t.Format(time.RFC3339) + "," + id + "," + value
}

func TestEnergyRequiresOneNumericRowPerMinute(t *testing.T) {
	start, end, err := Month("2024-02")
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for i := range 60 {
		when := start.Add(time.Duration(i)*time.Minute + 38*time.Second)
		rows = append(rows, energyRow(when, "zero", "0"), energyRow(when, "mixed", strconv.Itoa(i)))
		for _, id := range []string{"short", "minute", "repeated", "invalid", "missing", "extra"} {
			if i == 59 && (id == "short" || id == "minute") {
				continue
			}
			rows = append(rows, energyRow(when, id, "50"))
		}
	}
	rows = append(rows,
		energyRow(start, "minute", "50"), // 60 rows, two in minute zero, none in minute 59
		energyRow(start.Add(38*time.Second), "repeated", "52"),
		energyRow(start, "invalid", "NaN"),
		energyRow(start, "missing", "NA"),
		energyRow(start, "extra", "56"),
	)
	read := func() Hour {
		t.Helper()
		m := Manifest{Transform: snapshot.EnergyTransform}
		hours, err := scan(strings.NewReader(Header+"\n"+strings.Join(rows, "\n")), &m, start, end)
		if err != nil {
			t.Fatal(err)
		}
		if m.Counts.DuplicateRows != 1 || m.Counts.InvalidValue != 1 || m.Counts.MissingValue != 1 {
			t.Fatalf("row diagnostics changed: %+v", m.Counts)
		}
		return hours[0]
	}
	h := read()
	if len(h.IDs) != 8 || len(h.Levels) != 8 || h.Levels["minute"].Rows != 60 || h.Levels["repeated"].Max != 52 || len(h.LAeq) != 2 {
		t.Fatalf("eligibility changed extrema, counts, or reporting IDs: %+v", h)
	}
	if v, ok := h.LAeq["zero"]; !ok || v != 0 {
		t.Fatalf("missing zero: %v", h.LAeq)
	}
	// Closed-form sum for 60 levels 0,1,...,59 dB.
	want := 10 * math.Log10((1e6-1)/(math.Pow(10, .1)-1)/60)
	if math.Abs(h.LAeq["mixed"]-want) > 1e-10 {
		t.Fatal(h.LAeq)
	}
	slices.Reverse(rows)
	if !reflect.DeepEqual(h, read()) {
		t.Fatal("row order affected energy or eligibility")
	}
}

func TestEnergyAcrossMadridClockChanges(t *testing.T) {
	for _, tc := range []struct{ month, first, second string }{
		{"2024-03", "2024-03-31T01:00:00+01:00", "2024-03-31T03:00:00+02:00"},
		{"2024-10", "2024-10-27T02:00:00+02:00", "2024-10-27T02:00:00+01:00"},
	} {
		start, end, err := Month(tc.month)
		if err != nil {
			t.Fatal(err)
		}
		first, err := time.Parse(time.RFC3339, tc.first)
		if err != nil {
			t.Fatal(err)
		}
		first = first.In(start.Location())
		if first.Add(time.Hour).Format(time.RFC3339) != tc.second {
			t.Fatal("bad test clocks")
		}
		var rows []string
		for i := range 120 {
			rows = append(rows, energyRow(first.Add(time.Duration(i)*time.Minute), "A", strconv.Itoa(10+i/60)))
		}
		hours, err := scan(strings.NewReader(Header+"\n"+strings.Join(rows, "\n")), &Manifest{Transform: snapshot.EnergyTransform}, start, end)
		if err != nil {
			t.Fatal(err)
		}
		i := int(first.Sub(start) / time.Hour)
		if hours[i].LAeq["A"] != 10 || hours[i+1].LAeq["A"] != 11 {
			t.Fatalf("merged or lost elapsed hours in %s", tc.month)
		}
	}
}

func TestEnergyImportAndLegacyReplay(t *testing.T) {
	dir := t.TempDir()
	start, _, err := Month("2026-01")
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for i := range 60 {
		rows = append(rows, energyRow(start.Add(time.Duration(i)*time.Minute), "A", "0"))
	}
	if err := fixture.Write(dir, strings.Join(rows, "\n")); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, tc := range []struct {
		profile   snapshot.Adapter
		transform string
	}{
		{Profile, snapshot.Transform},
		{LevelProfile, snapshot.LevelTransform},
		{EnergyProfile, snapshot.EnergyTransform},
	} {
		s, err := snapshot.Import(dir, filepath.Join(dir, "inputs.json"), filepath.Join(dir, fixture.Stem+".zip"), "2026-01", tc.profile)
		if err != nil {
			t.Fatal(err)
		}
		if ids[s.ID] {
			t.Fatal("distinct transforms must have distinct IDs")
		}
		ids[s.ID] = true
		m, h, err := snapshot.Load(dir, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		value, ok := h[0].LAeq["A"]
		if m.Transform != tc.transform || h[0].Counts.Rows != 60 || value != 0 || ok != (tc.transform == snapshot.EnergyTransform) || (h[0].Levels == nil) != (tc.transform == snapshot.Transform) {
			t.Fatalf("unexpected %s index: %+v", m.Transform, h[0])
		}
	}
}
