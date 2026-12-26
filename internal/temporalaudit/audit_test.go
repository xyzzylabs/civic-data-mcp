package temporalaudit

import (
	"math"
	"slices"
	"strings"
	"testing"
)

const header = "id,snapshot_unix,device_unix,in_service\n"

func check(t *testing.T, c Config, roster, rows string) Report {
	t.Helper()
	r, err := Audit(c, strings.NewReader("id\n"+roster), strings.NewReader(header+rows))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range r.Bins {
		u := b.Reasons
		if b.NoRow+b.Listed != r.RosterSize || b.StaleOnly+b.Uncertain+b.Recent != b.Listed ||
			b.RecentInService > b.Recent || u.MissingOnly+u.InvalidOnly+u.FutureOnly+u.Mixed != b.Uncertain {
			t.Fatalf("inconsistent totals %+v", b)
		}
	}
	return r
}

func TestAgeAndClockEvidence(t *testing.T) {
	for _, tc := range []struct {
		device string
		maxAge int64
		want   evidence
	}{
		{"10000", 0, recent},
		{"9999", 0, stale},
		{"9100", 900, recent},
		{"9099", 900, stale},
		{"9099", 901, recent},
		{"10001", 900, future},
		{"", 900, missing},
		{"0", 900, missing},
		{"-1", 900, invalid},
		{"?", 900, invalid},
		{"10000.0", 900, invalid},
		{"1700000000000", 900, invalid},
		{"18446744073709551616", 900, invalid},
	} {
		if got := classify(10000, tc.device, false, tc.maxAge); got != tc.want {
			t.Errorf("device %q, cutoff %d: got %d want %d", tc.device, tc.maxAge, got, tc.want)
		}
	}
}

func TestMixedClocksAndServiceAreOrderIndependent(t *testing.T) {
	c := Config{10000, 10900, 900, 900}
	ids := "01\n1\n2\n3\n4\n5\n6\n7\n8\n9\n"
	rows := []string{
		"01,10000,9100,false", "01,10000,9099,true",
		"1,10000,10000,1", "1,10000,,0",
		"2,10010,9000,1", "2,10000,9099,true",
		"3,10000,0,", "3,10001,,1",
		"4,10000,broken,0",
		"5,10000,10001,true",
		"6,10000,9099,true", "6,10001,,0",
		"7,10000,10001,true", "7,10000,-1,",
		"8,10000,10001,true", "8,10000,10000,",
	}
	a := check(t, c, ids, strings.Join(rows, "\n"))
	want := Bin{Start: 10000, End: 10900, Listed: 9, NoRow: 1, StaleOnly: 1, Uncertain: 5, Reasons: Reasons{1, 1, 1, 2}, Recent: 3, RecentInService: 1}
	if len(a.Bins) != 1 || a.Bins[0] != want {
		t.Fatalf("got %+v, want %+v", a.Bins, want)
	}
	slices.Reverse(rows)
	b := check(t, c, ids, strings.Join(append(rows, rows...), "\n"))
	if !slices.Equal(a.Bins, b.Bins) || a.RowsSHA256 == b.RowsSHA256 || a.RowsRead*2 != b.RowsRead {
		t.Fatalf("repeated input changed counts or lost provenance: %+v", b)
	}
}

func TestHalfOpenSnapshotBinsAndAbsence(t *testing.T) {
	c := Config{10000, 12701, 900, 900}
	r := check(t, c, "A\nB\n", "A,9999,9999,1\nA,10000,9999,true\nB,10899,0,1\nB,10900,10000,false\nX,10900,10900,true\nA,12700,11000,0\nB,12701,12701,true")
	want := []Bin{
		{Start: 10000, End: 10900, Listed: 2, Recent: 1, RecentInService: 1, Uncertain: 1, Reasons: Reasons{MissingOnly: 1}},
		{Start: 10900, End: 11800, Listed: 1, Recent: 1, NoRow: 1},
		{Start: 11800, End: 12700, NoRow: 2},
		{Start: 12700, End: 12701, NoRow: 1, Listed: 1, StaleOnly: 1},
	}
	if !slices.Equal(r.Bins, want) || r.RowsRead != 7 || r.OutsideWindow != 2 || r.OutsideRoster != 1 {
		t.Fatalf("got %+v", r)
	}
	empty := check(t, c, "A\nB\n", "")
	if len(empty.Bins) != 4 {
		t.Fatal("missing empty intervals")
	}
	for _, b := range empty.Bins {
		if b.NoRow != 2 {
			t.Fatalf("carried evidence %+v", b)
		}
	}
	wide := check(t, Config{10000, 10001, math.MaxInt64, 0}, "A\n", "")
	if len(wide.Bins) != 1 || wide.Bins[0].End != 10001 {
		t.Fatal("bin overflow")
	}
}

func TestInvalidInputNeverProducesAbsence(t *testing.T) {
	c := Config{10000, 10900, 900, 900}
	for _, tc := range []struct{ roster, rows string }{
		{"id\n", header},
		{"id\nA\nA\n", header},
		{"id\n A\n", header},
		{"name\nA\n", header},
		{"id\nA\n", ""},
		{"id\nA\n", "id,device_unix,snapshot_unix,in_service\n"},
		{"id\nA\n", header + "A,10001,10001,1\nA,,12,1"},
		{"id\nA\n", header + "A,1700000000000,1,true"},
		{"id\nA\n", header + "A,10001,10001,unknown"},
		{"id\nA\n", header + "A,10000,10000"},
		{"id\nA\n", header + ",10000,10000,1"},
	} {
		if out, err := Audit(c, strings.NewReader(tc.roster), strings.NewReader(tc.rows)); err == nil || out.Bins != nil {
			t.Errorf("accepted %q %q", tc.roster, tc.rows)
		}
	}
	for _, bad := range []Config{{-1, 1, 1, 1}, {5, 5, 1, 1}, {6, 5, 1, 1}, {1, 2, 0, 0}, {1, 2, 1, -1}, {1, math.MaxInt64, 1, 1}, {0, maxBins + 1, 1, 1}} {
		if _, err := Audit(bad, strings.NewReader("id\nA\n"), strings.NewReader(header)); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	ids := "id\n"
	for i := 0; i <= maxCells/maxBins; i++ {
		ids += string(rune(0x400+i)) + "\n"
	}
	if _, err := Audit(Config{0, maxBins, 1, 0}, strings.NewReader(ids), strings.NewReader(header)); err == nil || !strings.Contains(err.Error(), "ID-bin") {
		t.Errorf("invalid cell bound: %v", err)
	}
}
