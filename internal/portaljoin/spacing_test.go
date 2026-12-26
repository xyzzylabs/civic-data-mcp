package portaljoin

import "testing"

func TestObservedSpacing(t *testing.T) {
	for _, c := range []struct {
		portal, field, kind string
		values              []string
		min, max, status    string
		repeated            int
	}{
		{"", "timestamp", "hour", []string{"2024-10-27T02:05:00+01:00", "2024-10-27T02:55:00+02:00", "2024-10-27T01:05:00Z", "2024-10-27T01:15:00.500Z"}, "10m0s", "10m0.5s", "unequal_observed_gaps", 1},
		{"", "date", "day", []string{"2024-03-01", "2024-02-28", "2024-02-29"}, "P1D", "P1D", "equal_observed_gaps", 0},
		{"idescat", "MONTH", "month", []string{"2023M12", "2024M01", "2024M02"}, "P1M", "P1M", "equal_observed_gaps", 0},
		{"idescat", "QUARTER", "quarter", []string{"2024Q3", "2024Q1"}, "P6M", "P6M", "insufficient_periods", 0},
	} {
		var rows []Row
		for _, v := range c.values {
			rows = append(rows, Row{c.field: v})
		}
		a := Axis{Status: "automatic", Selected: &Candidate{Kind: c.kind, Fields: []string{c.field}, Valid: len(rows)}}
		got := ObservedSpacing(c.portal, rows, a)
		if got == nil || got.Min != c.min || got.Max != c.max || got.Status != c.status || got.Repeated != c.repeated {
			t.Fatal(c, got)
		}
		a.Selected.ExplicitOnly = true
		if ObservedSpacing(c.portal, rows, a) != nil {
			t.Fatal("unreviewed clock")
		}
	}
	a := Axis{Status: "automatic", Selected: &Candidate{Kind: "hour", Fields: []string{"timestamp"}, Valid: 1}}
	if ObservedSpacing("", []Row{{"timestamp": "2024-10-27T02:30:00"}}, a) != nil {
		t.Fatal("floating clock")
	}
}
