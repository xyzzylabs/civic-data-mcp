package research

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func qualityFixture() qualityReport {
	// Full March DST month, a partial-year roll-up and an all-period roll-up.
	d := qualityReport{QualityIDs: QualityIDs{Schema: "research-quality/v1", Dataset: strings.Repeat("a", 64), Evidence: strings.Repeat("b", 64)}}
	for _, label := range []string{"2024-03", "2024", "all"} {
		p := QualityPeriod{Period: label, Hours: 743, Bicing: 740, Events: 2, Unresolved: 1, Strict: 20, Checked: 500, Observed: 680, Power: 743}
		for i := 1; i <= 10; i++ {
			p.Districts = append(p.Districts, QualityDistrict{Code: fmt.Sprintf("%02d", i), Name: fmt.Sprintf("District %d", i), Cells: 1, CellHours: 743, Noise: 400, Bicing: 590, Both: 350, Strict: 5, Checked: 300, Secondary: 2, SecondaryNoise: 1})
		}
		d.Periods = append(d.Periods, p)
	}
	return d
}

func saveQuality(t *testing.T, root string, b []byte) string {
	t.Helper()
	id := snapshot.Hash(b)
	dir := filepath.Join(root, "quality")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestQualityPinnedPeriod(t *testing.T) {
	d := qualityFixture()
	slices.Reverse(d.Periods[0].Districts)
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	id := saveQuality(t, root, raw)
	for _, label := range []string{"2024", "all", "2024-03"} {
		r, e := Quality(t.Context(), root, QualityRequest{id, label})
		if e != nil || r.ID != id || r.Dataset != d.Dataset || r.Evidence != d.Evidence || r.Period != label || r.Hours != 743 || r.Districts[0].Code != "01" || r.Caution == "" {
			t.Fatal(r, e)
		}
	}
	for _, q := range []QualityRequest{{id, ""}, {id, "2024-13"}, {id, "2024-2"}, {id, "2024-02"}, {id, "ALL"}, {"../x", "all"}} {
		if _, e := Quality(t.Context(), root, q); e == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	q := QualityRequest{id, "all"}
	if _, e := Quality(ctx, root, q); e != context.Canceled {
		t.Fatal("cancellation", e)
	}
	path := filepath.Join(root, "quality", id+".json")
	if os.WriteFile(path, append(raw, ' '), 0600) != nil {
		t.Fatal("fixture write")
	}
	if _, e := Quality(t.Context(), root, q); e == nil {
		t.Fatal("accepted digest mismatch")
	}
	if os.Remove(path) != nil || os.WriteFile(filepath.Join(root, "copy"), raw, 0600) != nil || os.Symlink("../copy", path) != nil {
		t.Fatal("link fixture")
	}
	if _, e := Quality(t.Context(), root, q); e == nil {
		t.Fatal("followed symlink")
	}
	alias := t.TempDir()
	source := t.TempDir()
	saveQuality(t, source, raw)
	if os.Symlink(filepath.Join(source, "quality"), filepath.Join(alias, "quality")) != nil {
		t.Fatal("link fixture")
	}
	if _, e := Quality(t.Context(), alias, q); e == nil {
		t.Fatal("followed directory symlink")
	}
}

func TestQualityRejectsInconsistentReports(t *testing.T) {
	root := t.TempDir()
	reject := func(b []byte) {
		t.Helper()
		if _, e := Quality(t.Context(), root, QualityRequest{saveQuality(t, root, b), "all"}); e == nil {
			t.Fatal("accepted inconsistent quality report")
		}
	}
	for _, change := range []func(*qualityReport){
		func(d *qualityReport) { d.Evidence = "unknown" },
		func(d *qualityReport) { d.Periods[0].Events++ },
		func(d *qualityReport) { d.Periods[0].Power = -1 },
		func(d *qualityReport) { d.Periods[0].Observed = 400 },
		func(d *qualityReport) { d.Periods[0].Period = "2024-10" },
		func(d *qualityReport) { d.Periods[1].Power-- },
		func(d *qualityReport) { d.Periods[0].Districts[0].Code = "02" },
		func(d *qualityReport) { d.Periods[0].Districts[0].Name = "" },
		func(d *qualityReport) { d.Periods = d.Periods[:2] },
		func(d *qualityReport) { d.Periods = append(d.Periods, d.Periods[0]) },
		func(d *qualityReport) { d.Periods[1].Districts[4].Noise++ },
		func(d *qualityReport) {
			for _, p := range d.Periods {
				p.Districts[0].Strict = 310
			}
		},
		func(d *qualityReport) {
			for _, p := range d.Periods {
				p.Districts[0].Noise = 350
			}
		},
		func(d *qualityReport) {
			for _, p := range d.Periods {
				p.Districts[0].Secondary = 3
			}
		},
		func(d *qualityReport) {
			for _, p := range d.Periods {
				p.Districts[0].CellHours++
			}
		},
	} {
		d := qualityFixture()
		change(&d)
		raw, _ := json.Marshal(d)
		reject(raw)
	}
	raw, _ := json.Marshal(qualityFixture())
	for _, replacement := range []string{"", `"power_hours":null,`, `"unknown":743,`, `"power_hours":743,"power_hours":743,`} {
		reject([]byte(strings.Replace(string(raw), `"power_hours":743,`, replacement, 1)))
	}
}
