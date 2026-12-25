package explore

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
)

type Check struct {
	Status           string `json:"status"`
	Mode             string `json:"mode"`
	Grain            string `json:"grain,omitempty"`
	SpatialPredicate string `json:"spatial_predicate,omitempty"`
	NeedsRadius      bool   `json:"needs_radius,omitempty"`
	Pairs            *int   `json:"total_pairs,omitempty"`
	Partial          *bool  `json:"partial,omitempty"`
	Cardinality      string `json:"cardinality,omitempty"`
	SharedSource     bool   `json:"shared_source,omitempty"`
	SHA256           string `json:"result_sha256,omitempty"`
	Note             string `json:"note,omitempty"`
}

func (a Anchor) matches(h Hit) bool {
	return a.SourceKey != "" && a.SourceKey == h.SourceKey ||
		a.SnapshotID != "" && a.SnapshotID == h.SnapshotID ||
		a.CaptureID != "" && a.CaptureID == h.CaptureID ||
		a.TableID != "" && a.TableID == h.TableID
}

// These relationships describe the role of each series. They do not prove
// time overlap, geometrical agreement or a row-level match.
func companion(a, b string) bool {
	for _, pair := range [][2]string{
		{catalog.BicingStatusID, catalog.BicingInfoID},
		{catalog.EquipmentID, catalog.NoiseID},
		{catalog.WeatherID, catalog.WeatherStationsID},
		{catalog.RoadStateID, catalog.RoadGeometryID},
		{catalog.GaugeValuesID, catalog.GaugeSitesID},
	} {
		if a == pair[0] && b == pair[1] || b == pair[0] && a == pair[1] {
			return true
		}
	}
	return false
}

func (e engine) related(ctx context.Context, root string, q RelatedRequest) (Page, error) {
	if q.CaptureID == "" && (q.Verify || q.Radius != 0) {
		return Page{}, invalid("use a sampled capture_id for pair checks")
	}
	idx, err := e.local(ctx, root, Filters{CatalogID: q.CatalogID})
	if err != nil {
		return Page{}, err
	}
	var a record
	for _, r := range idx.rows {
		if q.matches(r.Hit) {
			if a.Origin != "" && a.Origin != "catalog" && r.Origin == "catalog" {
				continue
			}
			if a.Origin != "" {
				return Page{}, fail("ambiguous_source", "use a distinct source or capture")
			}
			a = r
		}
	}
	if a.Origin == "" {
		return Page{}, fail("unknown_source", "use a source from search and select its catalog if needed")
	}
	if (q.Verify || q.Radius != 0) && (a.Status != "sampled" || a.entry == nil || a.entry.Profile == nil) {
		return Page{}, invalid("capture has no saved sample profile")
	}
	joins := map[string]*portaljoin.Request{}
	related := idx.rows[:0]
	for _, r := range idx.rows {
		if q.matches(r.Hit) || r.DatasetID == a.DatasetID && (r.Portal == a.Portal || r.Portal == "" || a.Portal == "") ||
			a.Month != "" && r.Month != "" && a.Month != r.Month ||
			a.Year != "" && r.Year != "" && a.Year != r.Year ||
			a.City != "" && r.City != "" && a.City != r.City {
			continue
		}
		if a.entry != nil && r.entry != nil {
			if s, ok := portalcatalog.Compatible(*a.entry, *r.entry, "", q.Radius); ok {
				r.Compatibility = &Check{Status: "structural", Mode: s.Mode, Grain: s.Grain, SpatialPredicate: s.SpatialPredicate, NeedsRadius: s.NeedsRadius, Note: s.Note}
				r.score += 80 + len(s.Modes)*4
				r.Reasons = append(r.Reasons, "compatible_fields")
				if s.Join != nil {
					joins[r.CaptureID] = s.Join
				}
			}
		}
		if r.Compatibility == nil && (q.Verify || q.Radius != 0) {
			continue
		}
		if companion(a.DatasetID, r.DatasetID) {
			r.score += 100
			r.Reasons = append(r.Reasons, "companion_dataset")
		}
		if a.Category != "other" && a.Category == r.Category {
			r.score += 20
			r.Reasons = append(r.Reasons, "same_topic")
		}
		if r.score == 0 {
			continue
		}
		if a.Portal != "" && a.Portal == r.Portal {
			r.score += 4
			r.Reasons = append(r.Reasons, "same_portal")
		}
		if a.City != "" && a.City == r.City {
			r.score += 5
			r.Reasons = append(r.Reasons, "same_city")
		}
		if a.Month != "" && a.Month == r.Month {
			r.score += 5
			r.Reasons = append(r.Reasons, "same_release_month")
		}
		if r.Status == "installed" {
			r.score += 5
			r.Reasons = append(r.Reasons, "installed")
		}
		related = append(related, r)
	}
	idx.rows = related
	idx.page.Note = "Topics and companions are suggestions. Structural compatibility uses profile fields only. Pair counts cover saved samples only and are absent for unchecked pairs."
	page, err := idx.finish(q.Offset, q.Limit)
	if err != nil || !q.Verify {
		return page, err
	}
	for _, r := range page.Matches {
		check := r.Compatibility
		join := joins[r.CaptureID]
		if join == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return Page{}, err
		}
		result, err := portaljoin.CheckCompatibility(ctx, root, portaljoin.CompatibilityRequest{Request: *join, Mode: "exact"})
		if err != nil {
			return Page{}, err
		}
		if result.Left != nil && (result.Left.Portal != a.Portal || result.Left.DatasetID != a.DatasetID) ||
			result.Right != nil && (result.Right.Portal != r.Portal || result.Right.DatasetID != r.DatasetID) {
			return Page{}, fail("digest_mismatch", "saved capture identity does not match the catalog")
		}
		check.Status, check.Pairs, check.Partial, check.Cardinality = result.Status, result.TotalPairs, result.Partial, result.Cardinality
		check.SharedSource, check.SHA256, check.Note = result.SharedSource, result.ResultSHA256, result.Note
	}
	return bounded(page)
}
