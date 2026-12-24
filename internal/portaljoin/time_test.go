package portaljoin

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func timeTestMadrid(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Madrid")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestTimeInference(t *testing.T) {
	loc := timeTestMadrid(t)
	for _, tc := range []struct {
		name        string
		row         Row
		fields      []string
		kind, local string
		explicit    bool
	}{
		{"group_by any", Row{"any": "2025", "civic_count": "2024"}, []string{"any"}, "year", "2025-01-01T00:00:00+01:00", false},
		{"Idescat", Row{"YEAR": "2025", "YEAR_label": "2025", "MUN": "080193"}, []string{"YEAR"}, "year", "2025-01-01T00:00:00+01:00", false},
		{"Socrata day", Row{"data": "2025-04-15T00:00:00.000"}, []string{"data"}, "day", "2025-04-15T00:00:00+02:00", false},
		{"Barcelona day", Row{"data_plantacio": "2026-12-02T00:00:00"}, []string{"data_plantacio"}, "day", "2026-12-02T00:00:00+01:00", false},
		{"AOC update", Row{"DataHoraActualitzacio": "2026-12-23T12:01:04"}, []string{"DataHoraActualitzacio"}, "hour", "2026-12-23T12:01:04+01:00", true},
		{"offset metadata", Row{"updated_at": "2025-04-11T08:30:00Z"}, []string{"updated_at"}, "hour", "2025-04-11T10:30:00+02:00", true},
		{"Catalan month", Row{"Any": json.Number("2025"), "Mes": "Març"}, []string{"Any", "Mes"}, "month", "2025-03-01T00:00:00+01:00", false},
		{"Spanish hour", Row{"Año": 2024.0, "MES": "febrero", "Día": "29", "Hora": 4}, []string{"Año", "MES", "Día", "Hora"}, "hour", "2024-02-29T04:00:00+01:00", true},
		{"English day", Row{"year": 2024, "month": 2, "day": 29}, []string{"year", "month", "day"}, "day", "2024-02-29T00:00:00+01:00", false},
		{"split clock", Row{"fecha": "2025-05-04", "hora": "04:20"}, []string{"fecha", "hora"}, "hour", "2025-05-04T04:20:00+02:00", true},
		{"split midnight", Row{"data": "2025-05-04T00:00:00.000", "hora": "04:20Z"}, []string{"data", "hora"}, "hour", "2025-05-04T06:20:00+02:00", false},
		{"period", Row{"període": "202504"}, []string{"període"}, "month", "2025-04-01T00:00:00+02:00", false},
		{"day first", Row{"fecha": "3/4/2025"}, []string{"fecha"}, "day", "2025-04-03T00:00:00+02:00", true},
		{"midnight with offset", Row{"date": "2025-03-31T00:00:00Z"}, []string{"date"}, "hour", "2025-03-31T02:00:00+02:00", false},
		{"UTC rollover", Row{"timestamp": "2025-03-31T22:15:00Z"}, []string{"timestamp"}, "hour", "2025-04-01T00:15:00+02:00", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := timeCandidates([]Row{tc.row}, nil, loc)
			if len(cs) != 1 || cs[0].Kind != tc.kind || !slices.Equal(cs[0].Fields, tc.fields) || cs[0].ExplicitOnly != tc.explicit || tc.explicit && cs[0].Note == "" {
				t.Fatalf("candidates: %+v", cs)
			}
			got, why := parseTime(tc.row, cs[0], loc)
			if why != "" || got.Grain != tc.kind || got.At.Format(time.RFC3339) != tc.local {
				t.Fatalf("got %+v (%q), want %s %s", got, why, tc.kind, tc.local)
			}
		})
	}
}

func TestTimeCandidateGuards(t *testing.T) {
	row := Row{"Codi": "2025", "MUN": "080193", "homes": 2025, "day": 12, "mes": 4, "hora": "13:15", "YEAR_label": "2025", "dia_setmana": "Dijous"}
	if got := timeCandidates([]Row{row}, nil, time.UTC); len(got) != 0 {
		t.Fatalf("unrelated names or standalone components: %+v", got)
	}
	fields := []Field{{Name: "data_inici"}, {Name: "data_final"}, {Name: "started", Type: "calendar_date"}}
	cs := timeCandidates([]Row{{"data_inici": "2025-04-10", "data_final": nil}}, fields, time.UTC)
	if len(cs) != 3 || cs[0].Fields[0] != "data_final" || cs[1].Fields[0] != "data_inici" || cs[2].Fields[0] != "started" {
		t.Fatalf("dates must stay distinct, including missing projections: %+v", cs)
	}
}

func TestTimeMissingAndInvalid(t *testing.T) {
	for _, tc := range []struct {
		value any
		why   string
	}{
		{nil, "missing"}, {"  ", "missing"}, {false, "invalid"}, {Row{}, "invalid"}, {"2025-02-29", "invalid"}, {"2025-04-31", "invalid"}, {"2025-04-15T24:00:00Z", "invalid"}, {"2025-04-15T00:00:00+14:30", "invalid"}, {"2025-04-15T00:00:00-00:00", "invalid"}, {"0000", "invalid"},
	} {
		_, why := parseTime(Row{"date": tc.value}, Candidate{Fields: []string{"date"}}, time.UTC)
		if why != tc.why {
			t.Errorf("%v: %q, want %q", tc.value, why, tc.why)
		}
	}
	for _, row := range []Row{{"year": 2025, "month": 2, "day": 29}, {"year": 2025, "month": 13, "day": 1}, {"year": "202503", "month": 1, "day": 1}} {
		if _, why := parseTime(row, Candidate{Fields: []string{"year", "month", "day"}}, time.UTC); why != "invalid" {
			t.Errorf("accepted %+v", row)
		}
	}
}

func TestTimeDaylightTransitions(t *testing.T) {
	loc := timeTestMadrid(t)
	c := Candidate{Fields: []string{"datetime"}, Kind: "hour"}
	for _, s := range []string{"2025-03-30T02:30:00", "2025-10-26T02:30:00"} {
		if _, why := parseTime(Row{"datetime": s}, c, loc); why != "invalid" {
			t.Errorf("accepted ambiguous or missing hour %s", s)
		}
		if _, why := parseTime(Row{"datetime": s}, c, time.UTC); why != "" {
			t.Errorf("rejected UTC hour %s", s)
		}
	}
	a, ea := parseTime(Row{"datetime": "2025-10-26T02:30:00+02:00"}, c, loc)
	b, eb := parseTime(Row{"datetime": "2025-10-26T02:30:00+01:00"}, c, loc)
	if ea != "" || eb != "" || a.At.Hour() != b.At.Hour() || b.At.Sub(a.At) != time.Hour {
		t.Fatalf("fold instants: %+v %+v", a, b)
	}
}
