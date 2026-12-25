package spatial

import (
	"testing"
	"time"
)

func TestElapsedHourPaging(t *testing.T) {
	for _, tc := range []struct{ a, b, next string }{
		{"2026-03-29T01:00:00+01:00", "2026-03-29T04:00:00+02:00", "2026-03-29T03:00:00+02:00"},
		{"2026-10-25T02:00:00+02:00", "2026-10-25T03:00:00+01:00", "2026-10-25T02:00:00+01:00"},
	} {
		q := SpatialRequest{Start: tc.a, End: tc.b, Limit: 1, Timezone: "Europe/Madrid"}
		first, n, rows, next, err := q.window()
		if err != nil || n != 2 || rows != 1 || next == "" || first.Location().String() != q.Timezone {
			t.Fatal(first, n, rows, next, err)
		}
		q.Cursor = next
		second, _, _, last, err := q.window()
		if err != nil || last != "" || second.Format(time.RFC3339) != tc.next || second.Sub(first) != time.Hour {
			t.Fatal(second, last, err)
		}
		q.Radius = 900
		_, _, _, _, err = q.window()
		code(t, err, "invalid_request")
	}
}
