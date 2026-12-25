package traffic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// These are independent raw CSV checks for the exact development pins.
// The normal test suite never opens operator stores.
func TestBarcelonaAprilTraffic(t *testing.T) {
	root := os.Getenv("CIVIC_TRAFFIC_STORE")
	if root == "" {
		t.Skip("requires April 2024 traffic imports")
	}
	gaps := []Gap{
		{"2024-04-03T16:00:00+02:00", "2024-04-08T14:00:00+02:00", "no_rows"},
		{"2024-04-18T12:00:00+02:00", "2024-04-19T09:00:00+02:00", "no_rows"},
	}
	for _, name := range []string{"trams", "itineraris"} {
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "examples", "traffic", name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var q Request
			if err = json.Unmarshal(b, &q); err != nil {
				t.Fatal(err)
			}
			r, err := Read(t.Context(), root, q)
			if err != nil {
				t.Fatal(err)
			}
			if r.Month != "2024-04" || r.ExpectedHours != 720 || r.ReportedHours != 581 || r.CurrentHours != 581 || r.MissingHours != 139 ||
				!slices.Equal(r.Gaps, gaps) || r.ExcludedClockRows != 0 || r.Evidence.Synthetic {
				t.Fatalf("unexpected coverage %+v", r)
			}
			s := r.Summary
			if name == "trams" {
				want := States{NoData: 762112, VeryFree: 311825, Free: 476082, Dense: 88807, VeryDense: 35165, Congestion: 18290, Closed: 23951, LevelRows: 930169, LocatedCurrent: 940542}
				if r.IDs != 532 || r.CurrentIDs != 414 || r.Geometry.ReferenceIDs != 527 || r.Geometry.InvalidLines != 0 ||
					!slices.Equal(r.Geometry.MissingIDs, []string{"535", "536", "537", "538", "539"}) ||
					s.First != "20240401000055" || s.Last != "20240430235052" || s.Rows != 1716232 || s.Current != 954120 || *s.States != want {
					t.Fatalf("unexpected state summary %+v %+v", s, s.States)
				}
			} else {
				want := Travel{Unavailable: 64760, UnavailablePositive: 25784, AvailableNonpositive: 50630, TotalSeconds: 31189639, MinSeconds: 79, MaxSeconds: 5062}
				if r.IDs != 78 || r.CurrentIDs != 51 || r.Geometry != nil || s.First != "20240401000554" || s.Last != "20240430235552" ||
					s.Rows != 252564 || s.Current != 137174 || *s.Travel != want {
					t.Fatalf("unexpected travel summary %+v %+v", s, s.Travel)
				}
			}
			t.Logf("request %s, result %s", r.Evidence.RequestSHA256, r.Evidence.OutputSHA256)
		})
	}
}
