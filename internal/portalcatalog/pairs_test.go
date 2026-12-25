package portalcatalog

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestPairCountsAgreeWithEnumeration(t *testing.T) {
	modes := []string{"space_time", "municipality_time", "space", "municipality", "time"}
	var entries []Entry
	for i := 0; i < 150; i++ {
		e := Entry{Portal: fmt.Sprint(i % 2), DatasetID: fmt.Sprint(i % 14), CaptureID: fmt.Sprint(i % 21)}
		if i%7 == 0 {
			e.CaptureID = ""
		}
		if i%11 == 0 {
			e.DatasetID = ""
		}
		for j, m := range modes {
			if i&(1<<j) != 0 {
				e.Modes = append(e.Modes, m)
			}
		}
		entries = append(entries, e)
	}
	count := 0
	pairs := map[string]int{}
	for i, a := range entries {
		for _, b := range entries[:i] {
			if a.DatasetID != "" && a.DatasetID == b.DatasetID && a.Portal == b.Portal || a.CaptureID != "" && a.CaptureID == b.CaptureID {
				continue
			}
			any := false
			for _, m := range a.Modes {
				if slices.Contains(b.Modes, m) {
					pairs[m]++
					any = true
				}
			}
			if any {
				count++
			}
		}
	}
	got := Assemble(entries).Stats
	if got.CompatiblePairs != count || !maps.Equal(got.Pairs, pairs) {
		t.Fatal(got, count, pairs)
	}
}

func TestLargeCatalogCounts(t *testing.T) {
	if testing.Short() {
		t.Skip("large synthetic catalog")
	}
	n := 30000
	entries := make([]Entry, n)
	for i := range entries {
		entries[i] = Entry{DatasetID: fmt.Sprint(i), Modes: []string{"time", "space", "space_time"}}
	}
	stats := Assemble(entries).Stats
	if stats.CompatiblePairs != n*(n-1)/2 || stats.Pairs["space_time"] != stats.CompatiblePairs {
		t.Fatal(stats)
	}
}

func TestVerifyMatchesRequiresAnchor(t *testing.T) {
	var problem *snapshot.Error
	if _, err := Search(t.Context(), t.TempDir(), Query{VerifyMatches: true}); !errors.As(err, &problem) || problem.Code != "invalid_request" {
		t.Fatal(err)
	}
}
