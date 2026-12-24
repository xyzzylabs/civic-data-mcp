package portaljoin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Independently tally the original filtered JSON-stat cubes, without
// using the portal decoder, the join key parser or calendar arithmetic.
// In the three fixtures time varies slowest and geography is a singleton.
func idescatOriginalPeriods(t *testing.T, dir, file, grain string) (map[string]int, int) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "data", file+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		ID        []string
		Size      []int
		Dimension map[string]struct{ Category struct{ Index []string } }
		Value     []*float64
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.ID) < 2 || len(raw.Size) != len(raw.ID) {
		t.Fatal("missing dimensions", file)
	}
	periods := raw.Dimension[raw.ID[0]].Category.Index
	if len(periods) == 0 || len(periods) != raw.Size[0] || raw.Size[1] != 1 || len(raw.Value)%len(periods) != 0 {
		t.Fatal("unexpected cube shape", file)
	}
	width := len(raw.Value) / len(periods)
	freq := map[string]int{}
	months := map[byte]int{'M': 1, 'Q': 3, 'S': 6}
	missing := 0
	for i, amount := range raw.Value {
		if amount == nil {
			missing++
			continue
		}
		code := periods[i/width]
		if len(code) < 6 || months[code[4]] == 0 {
			t.Fatal("unexpected period code", code)
		}
		n, err := strconv.Atoi(code[5:])
		if err != nil {
			t.Fatal(err)
		}
		endMonth := n * months[code[4]]
		k := code[:4]
		switch grain {
		case "quarter":
			k += "-Q" + strconv.Itoa((endMonth+2)/3)
		case "semester":
			k += "-S" + strconv.Itoa((endMonth+5)/6)
		}
		freq[k]++
	}
	return freq, missing
}

func TestIdescatPeriodsReal(t *testing.T) {
	dir := os.Getenv("CIVIC_IDESCAT_AUDIT")
	if dir == "" {
		t.Skip("set CIVIC_IDESCAT_AUDIT to the verified Idescat cohort")
	}
	j, err := os.ReadFile(filepath.Join(dir, "journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	var journal []struct {
		Dataset string `json:"dataset_id"`
		ID      string `json:"capture_id"`
	}
	if err := json.Unmarshal(j, &journal); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, "store")
	ids := map[string]string{}
	counts := map[string]int{}
	for _, v := range journal {
		ids[v.Dataset] = v.ID
		p, err := Profile(t.Context(), store, ProfileRequest{FullCube: true, CaptureIDs: []string{v.ID}})
		if err != nil {
			t.Fatalf("%s: %v", v.Dataset, err)
		}
		s, c := p.Scope.IdescatSelection, p.Time.Selected
		if s == nil || s.Table != v.Dataset || len(s.Time) != 1 || c == nil || c.Kind != strings.ToLower(s.Time[0]) || c.Valid != p.Scope.Rows || c.Valid == 0 {
			t.Fatalf("%s: inconsistent time axis %+v, publisher selection %+v", v.Dataset, c, s)
		}
		counts[c.Kind]++
	}
	t.Logf("%d full cubes, periods %v", len(ids), counts)
	const afi, xp, pibt = "afi/8604/8704/mun", "xp/9122/10002/mun", "pibt/21129/24938/cat"
	input := func(id string) Input {
		return Input{FullCube: true, CaptureIDs: []string{ids[id[:strings.LastIndex(id, "/")]]}}
	}
	for _, tc := range []struct {
		l, r, grain string
		municipal   bool
	}{
		{afi, xp, "semester", true},
		{afi, xp, "year", true},
		// The PIBT table only offers a regional aggregate. Check period
		// matching alone. These pairs do not imply a common geography.
		{afi, pibt, "quarter", false},
		{xp, pibt, "semester", false},
	} {
		lhs, ml := idescatOriginalPeriods(t, dir, strings.ReplaceAll(tc.l, "/", "-"), tc.grain)
		rhs, mr := idescatOriginalPeriods(t, dir, strings.ReplaceAll(tc.r, "/", "-"), tc.grain)
		var periods, pairs int
		for key, n := range lhs {
			if m := rhs[key]; m > 0 {
				periods++
				pairs += n * m
			}
		}
		got, err := Join(t.Context(), store, Request{Left: input(tc.l), Right: input(tc.r), Grain: tc.grain, SameMunicipality: tc.municipal, RequireComplete: true})
		if err != nil {
			t.Fatal(err)
		}
		if periods == 0 || pairs != got.TotalPairs || *got.MatchedBuckets != periods || got.Left.Excluded["missing_value"] != ml || got.Right.Excluded["missing_value"] != mr {
			t.Fatalf("%s / %s at %s: %d pairs in %d periods, expected %d pairs in %d periods, missing %d / %d", tc.l, tc.r, tc.grain, got.TotalPairs, *got.MatchedBuckets, pairs, periods, ml, mr)
		}
		t.Logf("%s / %s at %s: %d pairs, %d buckets, %d / %d unpublished cells", tc.l, tc.r, tc.grain, pairs, periods, ml, mr)
	}
}
