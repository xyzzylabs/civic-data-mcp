package portaljoin

import (
	"testing"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

func idescatTable(id string, rows ...Row) table {
	x := sample(rows...)
	x.scope.Portal = "idescat"
	x.scope.Mode = "jsonstat_cells"
	x.scope.DatasetID = id
	return x
}

func TestIdescatJoinMissingValues(t *testing.T) {
	left := idescatTable("pmh/446/477/mun",
		Row{"YEAR": "2022", "MUN": "080193", "value": nil, "status": "..", "status_label": "unavailable"},
		Row{"YEAR": "2022", "MUN": "080193", "value": 0.0, "status": "p", "status_label": "provisional"},
		Row{"YEAR": "2024", "MUN": "080193", "value": 2.0},
	)
	right := sample(Row{"year": 2022, "ine6": "080193", "value": nil})
	// Profiles count keys independently of nulls. Joint eligibility, like
	// actual joins, also requires a published observation for that cell.
	p, err := ProfileSample(portals.Result{
		Portal: left.scope.Portal, Mode: left.scope.Mode,
		Datasets: []portals.Dataset{{ID: left.scope.DatasetID}},
		Rows:     left.rows,
	})
	if err != nil || p.Time.Selected == nil || p.Time.Selected.Valid != 3 || p.MunicipalityTimeRows != 2 {
		t.Fatal(p, err)
	}
	for _, q := range []Request{
		{SameMunicipality: true},
		{Grain: "year"},
		{SameMunicipality: true, Grain: "year"},
	} {
		q.Left.Columns = []string{"value", "status", "status_label"}
		got := runJoin(t, left, right, q, "")
		n := 1
		if q.Grain == "" {
			n = 2
		}
		if got.TotalPairs != n || got.Left.Excluded["missing_value"] != 1 || got.Left.EligibleRows != 2 || got.Right.EligibleRows != 1 {
			t.Fatal(got)
		}
		m := got.Matches[0]
		if m.LeftOffset != 1 || m.LeftValues["value"] != 0.0 || m.LeftValues["status"] != "p" || m.LeftValues["status_label"] != "provisional" {
			t.Fatal(m)
		}
	}
	if left.rows[0]["status"] != ".." || left.rows[0]["value"] != nil {
		t.Fatal("suppressed cell was modified")
	}
	// Deliberate key-only projections are still usable for metadata joins.
	projected := idescatTable("pmh/446/477/mun", Row{"YEAR": "2022", "MUN": "080193"})
	if got := runJoin(t, projected, right, Request{Grain: "year", SameMunicipality: true}, ""); got.TotalPairs != 1 {
		t.Fatal(got)
	}
}

func TestIdescatJoinPeriods(t *testing.T) {
	ref := sample(Row{"date": "2024-12-31"}, Row{"date": "2025-01-01"}, Row{"date": "2025-03-31"}, Row{"date": "2025-04-01"}, Row{"date": "2025-07-01"})
	for _, tc := range []struct {
		dim, value, grain, bucket, end, finer string
		n                                     int
	}{
		{"YEAR", "2025", "year", "2025", "2026", "semester", 4},
		{"SEMESTER", "2025S1", "semester", "2025-S1", "2025-S2", "quarter", 3},
		{"SEMESTER", "2025S2", "semester", "2025-S2", "2026-S1", "month", 1},
		{"QUARTER", "2025Q1", "quarter", "2025-Q1", "2025-Q2", "month", 2},
		{"QUARTER", "2024Q4", "quarter", "2024-Q4", "2025-Q1", "day", 1},
		{"MONTH", "2025M04", "month", "2025-04", "2025-05", "day", 1},
	} {
		t.Run(tc.value, func(t *testing.T) {
			left := idescatTable("a/12/34/cat", Row{tc.dim: tc.value, "value": 7.0, "DAYSWEEK": "2024", "TIME": "0800", "YEAR_label": "2000"})
			q := Request{Grain: tc.grain, Start: tc.bucket, End: tc.end}
			match := runJoin(t, left, ref, q, "")
			if match.Left.Time.Kind != tc.grain || match.TotalPairs != tc.n || *match.MatchedBuckets != 1 || match.Matches[0].Bucket != tc.bucket {
				t.Fatal(match)
			}
			if tc.grain == "semester" || tc.grain == "quarter" {
				q.Start = tc.value
				runJoin(t, left, ref, q, "invalid_request")
			}
			runJoin(t, left, ref, Request{Grain: tc.finer}, "insufficient_precision")
			annual := runJoin(t, left, ref, Request{Grain: "year"}, "")
			if annual.Matches[0].Bucket != tc.value[:4] {
				t.Fatal(annual)
			}
			start, err := parseBucket(tc.bucket, tc.grain, timeTestMadrid(t))
			if err != nil || formatBucket(nextPeriod(start, tc.grain), tc.grain) != tc.end {
				t.Fatal(start, err)
			}
		})
	}
}

func TestIdescatJoinPeriodGuards(t *testing.T) {
	for _, bad := range []Row{
		{"YEAR": "2025M01"}, {"YEAR": "2001-2011"}, {"SEMESTER": "2025S3"},
		{"QUARTER": "2025Q0"}, {"QUARTER": "2025Q5"}, {"QUARTER": "0000Q1"},
		{"QUARTER": "2025S1"}, {"MONTH": "2025M00"}, {"MONTH": "2025M13"},
		{"MONTH": "2025"}, {"MONTH": nil}, {"YEAR_label": "2025", "DAYSWEEK": "2024", "TIME": "1300"},
		{"YEAR": "2025", "MONTH": "2025M03"},
	} {
		if a := temporalAxis(idescatTable("a/12/34/cat", bad), time.UTC); a.Selected != nil {
			t.Fatalf("inferred a period in %+v: %+v", bad, a)
		}
	}
	if a := temporalAxis(sample(Row{"QUARTER": "2025Q1", "MONTH": "2025M04"}), time.UTC); a.Selected != nil {
		t.Fatal("applied publisher-specific formats to another source", a)
	}
	for _, bad := range []string{"2025-Q0", "2025-Q5", "2025-Q01", "2025-01", "0000-Q1", "2025-S1"} {
		if _, err := parseBucket(bad, "quarter", time.UTC); err == nil {
			t.Fatal("invalid quarter", bad)
		}
	}
}

func TestIdescatPublishedTimeRole(t *testing.T) {
	page := portals.Result{
		Portal: "idescat", Datasets: []portals.Dataset{{ID: "a/12/34/cat"}},
		IdescatSelection: &portals.IdescatSelection{Time: []string{"QUARTER"}},
		Rows:             []Row{{"YEAR": "1988", "QUARTER": "2025Q1", "value": 2.0}},
	}
	p, err := ProfileSample(page)
	if err != nil || p.Time.Selected == nil || p.Time.Selected.Kind != "quarter" || len(p.Time.Candidates) != 1 {
		t.Fatal(p, err)
	}
	// Neither a category outside the publisher's role nor an absent
	// period in a projection can stand in for the actual time dimension.
	delete(page.Rows[0], "QUARTER")
	if p, err = ProfileSample(page); err != nil || p.Time.Status != "unavailable" {
		t.Fatal(p, err)
	}
	next := page
	next.IdescatSelection = &portals.IdescatSelection{Time: []string{"YEAR"}}
	if compatible(page, next) {
		t.Fatal("merged pages with different publisher roles")
	}
	// Existing leaf captures did not retain the publisher's role.
	page.IdescatSelection = nil
	if p, err = ProfileSample(page); err != nil || p.Time.Selected == nil || p.Time.Selected.Kind != "year" {
		t.Fatal(p, err)
	}
}

func TestIdescatMixedBucketBoundary(t *testing.T) {
	left := idescatTable("pibt/1/2/cat", Row{"QUARTER": "2025Q2", "value": 2.0})
	right := idescatTable("xp/1/2/mun", Row{"SEMESTER": "2025S1", "value": 5.0}, Row{"SEMESTER": "2025S2", "value": 6.0})
	m := runJoin(t, left, right, Request{Grain: "semester"}, "")
	if m.TotalPairs != 1 || m.Matches[0].Bucket != "2025-S1" || m.Matches[0].RightOffset != 0 {
		t.Fatal(m)
	}
	runJoin(t, left, right, Request{Grain: "quarter"}, "insufficient_precision")
	// At 22:00 UTC on 31 March, Madrid has already entered Q2.
	clock := sample(Row{"timestamp": "2025-03-31T22:00:00Z"})
	for zone, want := range map[string]int{"Europe/Madrid": 1, "UTC": 0} {
		if got := runJoin(t, left, clock, Request{Grain: "quarter", Timezone: zone}, ""); got.TotalPairs != want {
			t.Fatal(got)
		}
	}
}

func TestLongCalendarPlanning(t *testing.T) {
	b := testIndex(t)
	rows := []Row{pt(1.5, "2024-12-30"), pt(1.5, "2025-02-02"), pt(1.5, "2025-05-01")}
	left, right := syntheticCoverage(t, b, "a", "date", rows...), syntheticCoverage(t, b, "b", "date", rows...)
	for _, tc := range []struct {
		grain, start, end string
		buckets, pairs    int
	}{
		{"quarter", "2024-Q4", "2025-Q3", 3, 3},
		{"semester", "2024-S2", "2025-S2", 2, 5},
	} {
		p, err := Recommend(t.Context(), left, right, 10, tc.grain, true)
		if err != nil || !p.Verified || p.Options != 1 || p.Best.Start != tc.start || p.Best.End != tc.end || p.Best.MatchedBuckets != tc.buckets || p.Best.TotalPairs != tc.pairs {
			t.Fatal(p, err)
		}
	}
}
