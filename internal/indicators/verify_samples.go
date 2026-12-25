package indicators

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
)

func loadSample(ctx context.Context, root string, s SemanticSource, cache map[string]sample, budget *int64, areas *territoryIndex) (sample, error) {
	if cached, ok := cache[s.ID]; ok {
		return cached, nil
	}
	if s.indexed == nil || s.Availability != "sampled" && s.Availability != "empty" {
		return sample{}, nil
	}
	if !snapshot.DigestPattern.MatchString(s.CaptureID) {
		return sample{}, fail("digest_mismatch", "invalid capture ID")
	}
	dir := filepath.Join(root, "portal-pages")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return sample{}, fail("missing_file", "expected a local portal capture directory")
	}
	if err := charge(filepath.Join(dir, s.CaptureID+".json"), budget); err != nil {
		return sample{}, err
	}
	v, err := portalcatalog.VerifiedPage(ctx, root, *s.indexed)
	if err != nil {
		return sample{}, err
	}
	x := sample{areas: collectTerritories(s.Portal, v.Rows, areas), rows: len(v.Rows), more: v.More, territories: map[string]bool{}}
	hashes := make([]string, 0, x.rows)
	for _, r := range v.Rows {
		hashes = append(hashes, rowHash(r))
		// This is an administrative entity code, not necessarily a municipality.
		if s.Portal == "aoc" {
			switch code := r["CODI_ENS"].(type) {
			case string:
				if strings.TrimSpace(code) != "" {
					x.territories[code] = true
				}
			case json.Number:
				x.territories[code.String()] = true
			case float64:
				raw, _ := json.Marshal(code)
				x.territories[string(raw)] = true
			}
		}
	}
	slices.Sort(hashes)
	x.digest = snapshot.Hash([]byte(strings.Join(hashes, "")))
	cache[s.ID] = x
	return x, nil
}
func checkSamples(ctx context.Context, root string, a, b SemanticSource, cache map[string]sample, budget *int64, areas *territoryIndex) (SampleCheck, error) {
	x, err := loadSample(ctx, root, a, cache, budget, areas)
	if err != nil {
		return SampleCheck{}, err
	}
	y, err := loadSample(ctx, root, b, cache, budget, areas)
	if err != nil {
		return SampleCheck{}, err
	}
	c := SampleCheck{LeftID: a.CaptureID, RightID: b.CaptureID, LeftRows: x.rows, RightRows: y.rows, LeftMore: x.more, RightMore: y.more}
	switch {
	case x.digest == "" || y.digest == "":
		c.Status = "unavailable"
	case x.rows == 0 || y.rows == 0:
		c.Status = "empty_sample"
	case a.CaptureID == b.CaptureID:
		c.Status = "shared_capture"
	case x.digest == y.digest:
		c.Status = "identical_sample_rows"
	default:
		c.Status = "different_sample_rows"
	}
	if len(x.territories) > 0 && len(y.territories) > 0 {
		n := 0
		for k := range x.territories {
			if y.territories[k] {
				n++
			}
		}
		c.TerritoryOverlap = &n
	}
	return c, nil
}
