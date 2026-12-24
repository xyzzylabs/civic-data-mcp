package portalcatalog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Optional exhaustive check of both joint modes. It emits only offsets,
// identifiers, counts and digests, never original row values. A 1 km radius
// is a test parameter for two points, not a catalog default.
func TestCombinedCatalogMatrix(t *testing.T) {
	dir := os.Getenv("CIVIC_SCAN_MATRIX")
	if dir == "" {
		t.Skip("set CIVIC_SCAN_MATRIX to run all combined sample joins")
	}
	receipt, err := os.ReadFile(filepath.Join(dir, "receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r Receipt
	if err := json.Unmarshal(receipt, &r); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, "store")
	idx, err := load(store, r.CatalogID)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"space_time", "municipality_time"} {
		tested, hits := 0, 0
		for i, a := range idx.Entries {
			if !slices.Contains(a.Modes, mode) {
				continue
			}
			for _, b := range idx.Entries[i+1:] {
				if !slices.Contains(b.Modes, mode) {
					continue
				}
				s, ok := Compatible(a, b, mode, 0)
				if s.NeedsRadius {
					s, ok = Compatible(a, b, mode, 1000)
				}
				if !ok || s.Join == nil {
					t.Fatalf("missing suggestion %s: %s %s", mode, a.DatasetID, b.DatasetID)
				}
				got, err := portaljoin.Join(t.Context(), store, *s.Join)
				if err != nil || got.Left.EligibleRows < 1 || got.Right.EligibleRows < 1 {
					t.Fatalf("%s %s %s: %v", mode, a.DatasetID, b.DatasetID, err)
				}
				if got.TotalPairs > 0 {
					hits++
				}
				tested++
				bts, err := json.Marshal(map[string]any{"left": a.Portal + "/" + a.DatasetID, "right": b.Portal + "/" + b.DatasetID, "mode": mode, "join": s.Join, "total_pairs": got.TotalPairs, "result_sha256": got.ResultSHA256})
				if err != nil {
					t.Fatal(err)
				}
				fmt.Println(string(bts))
			}
		}
		if tested != idx.Stats.Pairs[mode] {
			t.Fatal(mode, tested, idx.Stats.Pairs[mode])
		}
		t.Logf("%s: %d tested, %d nonempty", mode, tested, hits)
	}
}

func TestCatalogReplayIntegrity(t *testing.T) {
	root := os.Getenv("CIVIC_SCAN_AUDIT")
	if root == "" {
		t.Skip("set CIVIC_SCAN_AUDIT to replay a real catalog")
	}
	raw, err := os.ReadFile(filepath.Join(root, "receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r Receipt
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(root, "store")
	idx, err := load(store, r.CatalogID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range idx.Entries {
		if e.Status == "blocked" {
			if len(e.Modes) > 0 || e.CaptureID != "" {
				t.Fatal("failed probe became a usable sample")
			}
			continue
		}
		page, err := portals.Replay(t.Context(), store, portals.Lookup{ID: e.CaptureID})
		if err != nil || page.Request.DatasetID != e.DatasetID || page.Portal != e.Portal || len(page.Rows) != e.Rows {
			t.Fatal(e.DatasetID, err)
		}
		p, err := Profile(page)
		if err != nil {
			t.Fatal(e.DatasetID, err)
		}
		expected, _ := json.Marshal(p)
		actual, _ := json.Marshal(e.Profile)
		if string(actual) != string(expected) || !slices.Equal(Modes(e, e), e.Modes) {
			t.Fatal("profile drift", e.DatasetID)
		}
	}
}
