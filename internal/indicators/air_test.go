package indicators

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

func airFixture(t *testing.T, rows string) (string, regions.Pack, regions.Source, snapshot.Snapshot) {
	t.Helper()
	for _, p := range semanticPacks(t) {
		src, ok := p.Find("girona-air-2025-04")
		if !ok {
			continue
		}
		root := t.TempDir()
		path := filepath.Join(t.TempDir(), src.Input.File)
		raw := []byte(strings.Join(src.Profile.Columns, ",") + "\n" + rows)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		src.Input.SHA256 = snapshot.Hash(raw)
		snap, err := snapshot.ImportPinned(root, path, src.Month, src.Adapter(), src.Input, src.AccessDate)
		if err != nil {
			t.Fatal(err)
		}
		return root, p, src, snap
	}
	t.Fatal("expected a Girona pack")
	return "", regions.Pack{}, regions.Source{}, snapshot.Snapshot{}
}

func TestAirAdapter(t *testing.T) {
	co := "17079,Girona,17079003,Station,2025-04-01,6,CO,mg/m3,41.9,2.8,0.3,,0" + strings.Repeat(",", 21) + "\n"
	no2 := strings.NewReplacer("17079003", "17079009", "6,CO,mg/m3", "8,NO2,µg/m3", "0.3,,0", "12,,7").Replace(co)
	root, p, src, snap := airFixture(t, co+no2)
	defs, err := installedAir(t.Context(), root, p, src, snap)
	if err != nil || len(defs) != 2 {
		t.Fatal(defs, err)
	}
	var carbon Definition
	for _, d := range defs {
		if d.Indicator == "co" {
			carbon = d
		}
		if d.Indicator == "no2" && !slices.Equal(d.Stations, []string{"17079009"}) {
			t.Fatal(d)
		}
	}
	if carbon.SourceUnit != "mg/m3" || carbon.Unit != "ug/m3" || !slices.Equal(carbon.Stations, []string{"17079003"}) {
		t.Fatal(carbon)
	}
	d := entry{Definition: carbon}
	ret, err := target(d, Selection{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := airSeries(t.Context(), root, d, ret)
	if err != nil || len(got.values) != 2 || len(got.labels) != 720 || got.labels[719] != "2025-04-30/h24" || got.values["2025-04-01/h01"] != 300 {
		t.Fatal(got.coverage(), err)
	}
	if _, ok := got.values["2025-04-01/h02"]; ok {
		t.Fatal("missing slot reported as an observation")
	}
	if v, ok := got.values["2025-04-01/h03"]; !ok || v != 0 {
		t.Fatal("reported zero lost")
	}
	if _, err := target(d, Selection{Station: "17079009"}); err == nil {
		t.Fatal("accepted another pollutant's station")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := airSeries(ctx, root, d, ret); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	copy := d
	copy.SourceUnit = "ug/m3"
	if _, err := airSeries(t.Context(), root, copy, ret); err == nil {
		t.Fatal("accepted a modified definition")
	}
	raw := filepath.Join(root, snap.ID, "source.csv")
	if err := os.Chmod(raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(raw, []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := installedAir(t.Context(), root, p, src, snap); err == nil {
		t.Fatal("accepted modified bytes")
	}
}

func TestAirReleaseGuards(t *testing.T) {
	row := "17079,Girona,17079003,Station,2025-04-01,8,NO2,ug/m3,41.9,2.8,1" + strings.Repeat(",", 23) + "\n"
	_, p, src, _ := airFixture(t, row)
	if !airQuery(p.City, p.Code, src) {
		t.Fatal("rejected pinned query")
	}
	for _, url := range []string{
		src.Input.URL + "&%24offset=1", src.Input.URL + "&%24limit=5000", src.Input.URL + "#fragment",
		strings.Replace(src.Input.URL, "17079", "08015", 1), strings.Replace(src.Input.URL, "2025-05-01", "2025-04-30", 1),
		strings.Replace(src.Input.URL, "5000", "200", 1), strings.Replace(src.Input.URL, "analisi.", "foreign.", 1),
	} {
		copy := src
		copy.Input.URL = url
		if airQuery(p.City, p.Code, copy) {
			t.Errorf("accepted modified query %s", url)
		}
	}
	profile := *src.Profile
	profile.Edition = "2024"
	other := src
	other.Profile = &profile
	if airQuery(p.City, p.Code, other) {
		t.Fatal("accepted a conflicting edition")
	}
	if airQuery(p.City, "08015", src) || airQuery("other", p.Code, src) {
		t.Fatal("accepted mismatched territory")
	}
	for _, rows := range []string{
		row + strings.Replace(row, "2025-04-01", "2025-04-01T00:00:00.000", 1),
		strings.Replace(row, "NO2", "NOX", 1), strings.Replace(row, "8,NO2", "88,XX", 1),
		strings.Replace(row, "17079003", "08015021", 1), strings.Replace(row, "ug/m3", "ppm", 1),
		strings.Replace(row, ",1,,", ",-999,,", 1), strings.Replace(row, ",1,,", ",NaN,,", 1),
		row + strings.NewReplacer("2025-04-01", "2025-04-02", "ug/m3", "mg/m3").Replace(row),
		strings.Repeat(row, 5000),
	} {
		root, p, src, snap := airFixture(t, rows)
		if _, err := installedAir(t.Context(), root, p, src, snap); err == nil {
			t.Error("accepted invalid observations")
		}
	}
}

func TestAirIndexBudget(t *testing.T) {
	row := "17079,Girona,17079003,Station,2025-04-01,8,NO2,ug/m3,41.9,2.8,1" + strings.Repeat(",", 23) + "\n"
	root, p, src, snap := airFixture(t, row)
	path := filepath.Join(root, snap.ID, "index.json")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 1+(64<<10)); err != nil {
		t.Fatal(err)
	}
	_, err := installedAir(t.Context(), root, p, src, snap)
	var se *snapshot.Error
	if !errors.As(err, &se) || se.Code != "budget_exceeded" {
		t.Fatal(err)
	}
}

func TestAirInstalledSeries(t *testing.T) {
	root := os.Getenv("CIVIC_DOMAIN_STORE")
	if root == "" {
		t.Skip("requires saved Catalan engineering releases")
	}
	e := library(semanticPacks(t))
	all, err := e.load(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defs, seriesCount, observed := 0, 0, 0
	cities, species := map[string]bool{}, map[string]bool{}
	for _, d := range all {
		if d.Method != airMethod {
			continue
		}
		defs++
		cities[d.City] = true
		species[d.Indicator] = true
		if d.Descriptive || !d.Installed || d.Unit != "ug/m3" || d.Grain != "source_slot" || d.Summary != "mean" || d.Clock == "UTC" || len(d.Stations) == 0 {
			t.Fatal(d)
		}
		if len(d.Stations) > 1 {
			if _, err := target(d, Selection{}); err == nil {
				t.Fatal("ambiguous station selection")
			}
		}
		for _, station := range d.Stations {
			s, err := airSeries(t.Context(), root, d, Territory{Station: station})
			if err != nil || len(s.labels) != 720 || len(s.values) == 0 || len(s.values) > 720 {
				t.Fatal(d, station, err)
			}
			seriesCount++
			observed += len(s.values)
		}
	}
	// Independent counts and means from the 13 pinned CSV files.
	if len(cities) != 13 || len(species) != 10 || defs != 84 || seriesCount != 99 || observed != 69153 {
		t.Fatal(len(cities), len(species), defs, seriesCount, observed)
	}
	t.Logf("%d definitions, %d station series, %d reported slots", defs, seriesCount, observed)
	for _, tc := range []struct {
		id, city    string
		common      int
		left, right float64
	}{
		{"no2", "badalona", 676, 15.483727810650887, 15.95266272189349},
		{"co", "mataro", 704, 292.7556818181818, 219.17613636363636},
		{"pm25", "mataro", 707, 7.264497878359265, 7.666195190947666},
	} {
		q := CompareRequest{Indicator: tc.id, Baseline: Selection{SourceKey: "girona-air-2025-04"}, Comparison: Selection{SourceKey: tc.city + "-air-2025-04"}}
		v, err := e.compare(t.Context(), root, q)
		if err != nil || v.Status != "partial" || len(v.Rows) != 1 || *v.Observed != tc.common || *v.Shared != 720 ||
			math.Abs(v.Rows[0].Baseline-tc.left) > 1e-10 || math.Abs(v.Rows[0].Comparison-tc.right) > 1e-10 {
			t.Fatal(tc, v, err)
		}
	}
}
