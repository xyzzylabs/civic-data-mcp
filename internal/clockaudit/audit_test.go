package clockaudit

import (
	"crypto/sha256"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func check(t *testing.T, c Config, rows string) Report {
	t.Helper()
	raw := header + "\n" + rows
	got, err := Audit(c, strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	p, d := got.Pairs, got.Device
	if got.Rows != p.Matched+p.Mismatched+p.Uncheckable ||
		got.Rows != d.Missing+d.Invalid+d.Uncheckable+d.Future+d.WithinLimit+d.Delayed ||
		p.AmbiguousMatched > p.Matched || p.AmbiguousMatched > p.Ambiguous ||
		got.InputSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) {
		t.Fatalf("inconsistent totals or digest %+v", got)
	}
	return got
}

func TestExplicitClockPairs(t *testing.T) {
	for _, tc := range []struct {
		zone, utc, local string
		want             Pairs
	}{
		{"Europe/Madrid", "2024-03-31T00:59:59Z", "2024-03-31T01:59:59", Pairs{Matched: 1}},
		{"Europe/Madrid", "2024-03-31T01:00:00Z", "2024-03-31T02:00:00", Pairs{Uncheckable: 1, Nonexistent: 1}},
		{"Europe/Madrid", "2024-03-31T01:00:00Z", "2024-03-31T03:00:00", Pairs{Matched: 1}},
		{"Europe/Madrid", "2024-10-27T00:30:00Z", "2024-10-27T02:30:00", Pairs{Matched: 1, Ambiguous: 1, AmbiguousMatched: 1}},
		{"Europe/Madrid", "2024-10-27T01:30:00Z", "2024-10-27T02:30:00", Pairs{Matched: 1, Ambiguous: 1, AmbiguousMatched: 1}},
		{"Europe/Madrid", "2024-10-27T02:30:00Z", "2024-10-27T02:30:00", Pairs{Mismatched: 1, Ambiguous: 1}},
		{"Europe/Madrid", "", "2024-10-27T02:30:00", Pairs{Uncheckable: 1, Ambiguous: 1, MissingUTC: 1}},
		{"Australia/Lord_Howe", "2024-04-06T14:45:00Z", "2024-04-07T01:45:00", Pairs{Matched: 1, Ambiguous: 1, AmbiguousMatched: 1}},
		{"Australia/Lord_Howe", "2024-04-06T15:15:00Z", "2024-04-07T01:45:00", Pairs{Matched: 1, Ambiguous: 1, AmbiguousMatched: 1}},
		{"Australia/Lord_Howe", "2024-10-05T15:45:00Z", "2024-10-06T02:15:00", Pairs{Uncheckable: 1, Nonexistent: 1}},
		{"Pacific/Apia", "2011-12-30T12:00:00Z", "2011-12-30T12:00:00", Pairs{Uncheckable: 1, Nonexistent: 1}},
		{"Asia/Kathmandu", "2024-02-29T18:15:00Z", "2024-03-01T00:00:00", Pairs{Matched: 1}},
		{"UTC", "2024-02-29T18:15:00Z", "2024-03-01T00:00:00", Pairs{Mismatched: 1}},
		{"UTC", "2024-02-29T18:15:00+00:00", "2024-02-29T18:15:00Z", Pairs{Uncheckable: 1, InvalidUTC: 1, InvalidLocal: 1}},
		{"UTC", "2024-02-29T18:15:00.1Z", "2024-02-30T00:00:00", Pairs{Uncheckable: 1, InvalidUTC: 1, InvalidLocal: 1}},
		{"UTC", "", "", Pairs{Uncheckable: 1, MissingUTC: 1, MissingLocal: 1}},
	} {
		r := check(t, Config{tc.zone, 1, 0}, "a,"+tc.utc+","+tc.local+",,")
		if r.Pairs != tc.want {
			t.Errorf("%s %q %q: got %+v want %+v", tc.zone, tc.utc, tc.local, r.Pairs, tc.want)
		}
		if r.Pairs.InvalidUTC+r.Pairs.MissingUTC > 0 && r.Timeline.Keys != 0 {
			t.Fatal("guessed UTC")
		}
	}
}

func TestTimelineAndDelays(t *testing.T) {
	c := Config{"UTC", 60, 10}
	rows := []string{
		"01,2000-01-01T00:03:00Z,2000-01-01T00:03:00,2000-01-01T00:03:00Z,ok",
		"01,2000-01-01T00:00:00Z,2000-01-01T00:00:00,1999-12-31T23:59:50Z,x",
		"01,2000-01-01T00:00:00Z,2000-01-01T00:00:00,1999-12-31T23:59:50Z,y",
		"01,2000-01-01T00:00:00Z,2000-01-01T00:00:00,1999-12-31T23:59:50Z,\"y\"",
		"01,2000-01-01T00:00:00Z,2000-01-01T00:00:00,1999-12-31T23:59:49Z,y",
		"1,2000-01-01T00:01:00Z,2000-01-01T00:01:00,2000-01-01T00:01:01Z,y",
		"1,2000-01-01T00:01:00Z,2000-01-01T00:01:01,2000-01-01T00:01:01Z,y",
		"01,2000-01-01T00:05:01Z,2000-01-01T00:05:01,,\"a,b\"",
		"1,2000-01-01T00:02:00Z,,invalid,z",
		"1,invalid,,2000-01-01T00:02:00Z,z",
	}
	a := check(t, c, strings.Join(rows, "\n"))
	slices.Reverse(rows)
	b := check(t, c, strings.Join(rows, "\r\n")+"\r\n")
	want := Timeline{IDs: 2, Keys: 5, DuplicateRows: 1, ConflictKeys: 2, GapIntervals: 1, MissingSlots: 2, Irregular: 1}
	if a.Timeline != want || b.Timeline != want || a.InputSHA256 == b.InputSHA256 || a.Pairs != b.Pairs {
		t.Fatalf("%+v %+v", a, b)
	}
	for _, d := range []Device{a.Device, b.Device} {
		if d.WithinLimit != 4 || d.Delayed != 1 || d.Future != 2 || d.Missing != 1 || d.Invalid != 1 || d.Uncheckable != 1 || d.MaxObserved == nil || *d.MaxObserved != 11 {
			t.Errorf("delay counts %+v", d)
		}
	}
	if !slices.Equal(a.Examples["gap"], []int{1}) || !slices.Equal(a.Examples["conflict"], []int{3, 7}) {
		t.Fatal(a.Examples)
	}
}

func TestBoundsAndPrivacy(t *testing.T) {
	c := Config{"UTC", 1, 0}
	empty := check(t, c, "")
	if empty.Rows != 0 || empty.Device.MaxObserved != nil || empty.Timeline != (Timeline{}) {
		t.Fatal(empty)
	}
	r := check(t, c, strings.Repeat("a,,,,\n", 5))
	if len(r.Examples["missing_utc"]) != 3 || r.Device.MaxObserved != nil {
		t.Fatal(r)
	}
	extreme := check(t, c, "a,9999-12-31T23:59:59Z,,0001-01-01T00:00:00Z,\na,0001-01-01T00:00:00Z,,0001-01-01T00:00:00Z,")
	if extreme.Timeline.MissingSlots != 315537897598 || *extreme.Device.MaxObserved != 315537897599 || extreme.Device.WithinLimit != 1 {
		t.Fatal(extreme)
	}
	for _, zone := range []string{"", "Local", "localtime", "/etc/passwd", "UTC+1", "../UTC", "right/UTC", "posix/UTC", "No/SuchZone"} {
		if _, err := Audit(Config{zone, 1, 0}, strings.NewReader(header)); err == nil {
			t.Errorf("accepted %q", zone)
		}
	}
	for _, bad := range []string{"", "wrong", header + "\n\n", header + "\nprivate-id,1,2", header + "\n,,,,", header + "\n bad,,,,", header + "\n" + strings.Repeat("a", 129) + ",,,,", header + "\na,,,,\"bad", header + "\na,,,,\x00", header + "\na,,,,\xff", header + "\na,,,," + strings.Repeat("v", maxLine)} {
		got, err := Audit(c, strings.NewReader(bad))
		if err == nil || got.Schema != "" || strings.Contains(err.Error(), "private-id") {
			t.Errorf("accepted malformed input or disclosed ID: %v", err)
		}
	}
	failing := io.MultiReader(strings.NewReader(header+"\na,,,,\n"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if out, err := Audit(c, failing); err == nil || out.Schema != "" {
		t.Fatal("partial report")
	}
}

func TestStreamLimits(t *testing.T) {
	fullLine := "a,,,," + strings.Repeat("v", maxLine-5)
	check(t, Config{"UTC", 1, 0}, fullLine+"\r\n")
	for _, tc := range []struct {
		line   string
		n      int
		reason string
	}{
		{"a,,,,\n", maxRows + 1, "100000"},
		{fullLine + "\n", maxBytes/(maxLine+1) + 1, "16 MiB"},
	} {
		in := io.MultiReader(strings.NewReader(header+"\n"), strings.NewReader(strings.Repeat(tc.line, tc.n)))
		if _, err := readRows(in, func([]string) {}); err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Fatalf("expected %s, got %v", tc.reason, err)
		}
	}
}
