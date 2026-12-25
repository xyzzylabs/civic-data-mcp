package portaljoin

import (
	"context"
	"errors"
	"testing"
)

func TestQualityCalendarLabels(t *testing.T) {
	for _, tc := range []struct {
		grain, first, last, start, end string
		slots                          int
	}{
		{"hour", "2024-10-27T02:00:00+02:00", "2024-10-27T02:00:00+01:00", "", "", 2},
		{"hour", "2024-03-31T01:00:00+01:00", "2024-03-31T03:00:00+02:00", "", "", 2},
		{"day", "2024-03-30", "2024-04-01", "", "", 3},
		{"month", "2023-12", "2024-02", "", "", 3},
		{"quarter", "2023-Q4", "2024-Q1", "", "", 2},
		{"semester", "2023-S2", "2024-S1", "", "", 2},
		{"year", "0001", "9999", "", "", 9999},
		{"day", "2024-02-28", "2024-03-01", "2024-02-27", "2024-03-03", 5},
	} {
		q := Request{Grain: tc.grain, Start: tc.start, End: tc.end}
		w, err := q.validate()
		if err != nil {
			t.Fatal(err)
		}
		c, err := qualityCalendar([]keyed{{bucket: tc.last}, {bucket: tc.first}, {bucket: tc.first}}, tc.grain, q, w)
		if err != nil || c.First != tc.first || c.Last != tc.last || c.Observed != 2 || *c.Span != tc.slots || *c.Absent != tc.slots-2 {
			t.Fatal(tc, c, err)
		}
		empty, err := qualityCalendar(nil, tc.grain, q, w)
		if err != nil || empty.Observed != 0 || tc.start == "" && empty.Absent != nil || tc.start != "" && *empty.Absent != tc.slots {
			t.Fatal(empty, err)
		}
	}
}

func TestQualityDuplicateProjection(t *testing.T) {
	rows := []Row{{"a": 1, "b": nil}, {"b": nil, "a": 1}, {"a": 1}, {"a": "1", "b": nil}, {"a": 1, "b": ""}}
	if n, err := qualityDuplicates(t.Context(), rows); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := qualityDuplicates(ctx, rows); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
