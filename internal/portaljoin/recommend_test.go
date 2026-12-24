package portaljoin

import (
	"context"
	"strings"
	"testing"
	"time"
)

func testIndex(t *testing.T) *Territories {
	t.Helper()
	dir := t.TempDir()
	id := territoryTable(t, dir, westTerritory, `080023;East;"SRID=4326;POLYGON((2 41,3 41,3 42,2 42,2 41))"`)
	b, err := LoadTerritories(t.Context(), dir, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func syntheticCoverage(t *testing.T, b *Territories, id, field string, rows ...Row) *PreparedCoverage {
	t.Helper()
	loc, err := zone("")
	if err != nil {
		t.Fatal(err)
	}
	d := table{scope: Scope{SampleID: strings.Repeat(id[:1], 64), DatasetID: id, Portal: "barcelona", Rows: len(rows)},
		fields: []Field{{Name: "lat"}, {Name: "lon"}, {Name: field, Type: "timestamp"}}, rows: rows}
	p, err := measure(t.Context(), d, loc, b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func pt(x float64, date string) Row { return Row{"lat": 41.5, "lon": x, "date": date} }

func TestPlanCalendarContinuity(t *testing.T) {
	b := testIndex(t)
	for _, tc := range []struct {
		name       string
		stamps     []string
		start, end string
	}{
		{"spring", []string{"2025-03-30T01:00:00+01:00", "2025-03-30T03:00:00+02:00"}, "2025-03-30T01:00:00+01:00", "2025-03-30T04:00:00+02:00"},
		{"autumn", []string{"2025-10-26T02:00:00+02:00", "2025-10-26T02:00:00+01:00"}, "2025-10-26T02:00:00+02:00", "2025-10-26T03:00:00+01:00"},
		{"days", []string{"2025-03-30", "2025-03-31"}, "2025-03-30", "2025-04-01"},
		{"leap", []string{"2024-02-28", "2024-02-29"}, "2024-02-28", "2024-03-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []Row{pt(1.5, tc.stamps[1]), pt(1.5, tc.stamps[0])}
			l, r := syntheticCoverage(t, b, "a", "date", rows...), syntheticCoverage(t, b, "b", "date", rows...)
			plan, err := Recommend(t.Context(), l, r, 10, "", true)
			if err != nil || !plan.Verified || plan.Options != 1 || plan.Best.Start != tc.start || plan.Best.End != tc.end || plan.Best.MatchedBuckets != 2 {
				t.Fatalf("%+v %v", plan, err)
			}
		})
	}
}
func TestPlanCommonSupport(t *testing.T) {
	b := testIndex(t)
	a, z := "2025-01-01", "2025-01-03"
	l := syntheticCoverage(t, b, "a", "date", pt(1.5, a), pt(2.4, z))
	for _, tc := range []struct {
		want, grain string
		rows        []Row
	}{
		{"no_joint_support", "", []Row{pt(2.4, a), pt(1.5, z)}},
		{"no_spatial_match", "", []Row{pt(1.7, a)}},
		{"no_common_time", "", []Row{pt(1.5, "2025-01-02")}},
		{"insufficient_precision", "hour", []Row{pt(1.5, a)}},
		{"no_eligible_rows", "", []Row{pt(2, a)}},
		{"matched", "month", []Row{pt(1.5, "2025-01-02")}},
	} {
		r := syntheticCoverage(t, b, "b", "date", tc.rows...)
		plan, err := Recommend(t.Context(), l, r, 1000, tc.grain, true)
		if err != nil || plan.Status != tc.want || (plan.Best != nil) != (tc.want == "matched") {
			t.Errorf("%+v %v", plan, err)
		}
	}
	if _, err := Recommend(t.Context(), l, l, 1, "", true); err == nil {
		t.Fatal("accepted same sample")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Recommend(ctx, l, l, 1, "", true); err != context.Canceled {
		t.Fatal(err)
	}
}
func TestRunRankingAndHoles(t *testing.T) {
	loc, _ := zone("")
	counts := map[cell]int{}
	add := func(code string, day, count int) {
		counts[cell{code, time.Date(2025, 1, day, 0, 0, 0, 0, loc)}] = count
	}
	add("a", 1, 500)
	for _, code := range []string{"a", "b"} {
		add(code, 3, 1)
		add(code, 4, 1)
		add(code, 6, 1)
		add(code, 7, 1)
	}
	best, n := bestRun(counts, loc, "day")
	if n != 5 || best.code != "a" || best.buckets != 2 || best.start.Day() != 6 || best.end.Day() != 8 {
		t.Fatal(best, n)
	}
	add("b", 3, 2)
	best, _ = bestRun(counts, loc, "day")
	if best.code != "b" || best.start.Day() != 3 || best.pairs != 3 {
		t.Fatal(best)
	}
}
func TestSampleReviewAndExclusions(t *testing.T) {
	b := testIndex(t)
	inventory := func(date string) Row { return Row{"lat": 41.5, "lon": 1.5, "Data_Alta": date} }
	l := syntheticCoverage(t, b, "740f191e-49bb-41a9-8f84-ea887495b74a", "Data_Alta", inventory("2000-01-01"), inventory("2000-02-01"))
	r := syntheticCoverage(t, b, "b", "date", pt(1.5, "2000-01-01"))
	if l.Coverage.TimeRows != 2 || l.Coverage.Excluded["suspect_time"] != 1 || l.Coverage.EligibleRows != 1 {
		t.Fatal(l.Coverage)
	}
	p, err := Recommend(t.Context(), l, r, 1000, "year", true)
	if err != nil || !p.Verified || p.Best.TotalPairs != 1 || !p.Best.Join.ExcludeSuspectDates {
		t.Fatal(p, err)
	}
	m := syntheticCoverage(t, b, "263e635b-eaf4-4b66-9156-09f4331d5017", "CODI", Row{"lat": 41.5, "lon": 1.5, "CODI": "2000-01-01"})
	if m.Coverage.Status != "needs_review" || m.Coverage.LocatedRows != 1 || m.Coverage.EligibleRows != 0 {
		t.Fatal(m.Coverage)
	}
	p, err = Recommend(t.Context(), m, r, 10, "", true)
	if err != nil || p.Status != "needs_review" || p.Best != nil {
		t.Fatal(p, err)
	}
}
func TestPlanRejectsInvalidInputs(t *testing.T) {
	ctx := t.Context()
	for _, q := range []PlanRequest{{}, {LeftSampleID: "a", RightSampleID: "a"}, {LeftSampleID: "a", Grain: "year"}, {LeftSampleID: "a", Timezone: "local"}} {
		if _, err := Plan(ctx, t.TempDir(), q); err == nil {
			t.Fatal(q)
		}
	}
	budget := byteLimit
	if _, err := loadSide(ctx, t.TempDir(), Input{SampleID: "a", CaptureIDs: []string{"b"}}, &budget); err == nil {
		t.Fatal("mixed identifiers")
	}
}
