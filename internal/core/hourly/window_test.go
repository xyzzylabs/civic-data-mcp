package hourly

import (
	"errors"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestElapsedHourBoundaries(t *testing.T) {
	const zone = "Europe/Madrid"
	for _, tc := range []struct {
		month, start, end string
		hours             int
		code              string
	}{
		{"2026-03", "2026-03-01T00:00:00+01:00", "2026-04-01T00:00:00+02:00", 743, ""},
		{"2026-03", "2026-03-29T02:00:00+01:00", "2026-03-29T03:00:00+02:00", 0, "invalid_request"},
		{"2026-10", "2026-10-25T02:00:00+02:00", "2026-10-25T02:00:00+01:00", 1, ""},
		{"2026-10", "2026-10-25T02:00:00+01:00", "2026-10-25T02:00:00+02:00", 0, "invalid_request"},
		{"2026-10", "2026-10-31T23:00:00+01:00", "2026-11-01T01:00:00+01:00", 0, "outside_coverage"},
	} {
		q := Request{Start: tc.start, End: tc.end, Timezone: zone, Grain: "hour"}
		_, first, last, err := CoverageRange(q, snapshot.Manifest{DeclaredMonth: tc.month, Timezone: zone})
		if tc.code != "" {
			var e *snapshot.Error
			if !errors.As(err, &e) || e.Code != tc.code {
				t.Errorf("%s to %s: expected %s, got %v", tc.start, tc.end, tc.code, err)
			}
		} else if err != nil || last-first != tc.hours {
			t.Errorf("%s to %s: expected %d elapsed hours, got %d (%v)", tc.start, tc.end, tc.hours, last-first, err)
		}
	}
}
