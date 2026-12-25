package portalcatalog

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type ExpansionQuery struct {
	ExpansionID  string `json:"expansion_id"`
	CaptureID    string `json:"capture_id,omitempty" jsonschema:"Filter by either original matrix capture ID."`
	Mode         string `json:"mode,omitempty"`
	Decision     string `json:"decision,omitempty"`
	CompleteOnly bool   `json:"complete_only,omitempty" jsonschema:"Only measured matches where both queries returned their complete selections."`
	Offset       int    `json:"offset,omitempty"`
	Limit        int    `json:"limit,omitempty"`
}
type ExpansionRef struct {
	Capture  string `json:"capture_id"`
	Portal   string `json:"portal"`
	Dataset  string `json:"dataset_id"`
	Kind     string `json:"kind"`
	Rows     int    `json:"rows"`
	Pages    int    `json:"pages"`
	Total    *int   `json:"publisher_total,omitempty"`
	Complete bool   `json:"complete_query"`
	Stop     string `json:"stop,omitempty"`
}
type ExpansionPage struct {
	Sources    []ExpansionRef   `json:"sources"`
	Summary    ExpansionSummary `json:"summary"`
	Query      ExpansionQuery   `json:"query"`
	Checks     []ExpansionCheck `json:"checks"`
	Total      int              `json:"total"`
	NextOffset *int             `json:"next_offset,omitempty"`
	SHA256     string           `json:"result_sha256,omitempty"`
}

// ReadExpansion verifies the stored report. Pass a check's assessment
// to AssessQuality to reconstruct its evidence from local source bytes.
func ReadExpansion(ctx context.Context, root string, q ExpansionQuery) (ExpansionPage, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Offset < 0 || q.Offset > maxExpansionPairs || q.Limit < 1 || q.Limit > 20 ||
		q.CaptureID != "" && !snapshot.DigestPattern.MatchString(q.CaptureID) ||
		!slices.Contains([]string{"", "space_time", "municipality_time"}, q.Mode) ||
		!slices.Contains([]string{"", "blocked", "needs_review", "candidate_for_review"}, q.Decision) {
		return ExpansionPage{}, fail("invalid_request", "invalid expansion filters or pagination")
	}
	if err := ctx.Err(); err != nil {
		return ExpansionPage{}, err
	}
	r, err := loadExpansion(root, q.ExpansionID)
	if err != nil {
		return ExpansionPage{}, err
	}
	if q.CaptureID != "" && !slices.ContainsFunc(r.Sources, func(s ExpansionSource) bool { return q.CaptureID == s.Capture }) {
		return ExpansionPage{}, fail("capture_not_found", "capture absent from expansion")
	}
	shown := map[string]bool{}
	p := ExpansionPage{Sources: []ExpansionRef{}, Summary: r.Summary, Query: q, Checks: []ExpansionCheck{}}
	for _, v := range r.Checks {
		if q.CaptureID != "" && v.Left != q.CaptureID && v.Right != q.CaptureID || q.Mode != "" && v.Mode != q.Mode || q.Decision != "" && v.Decision != q.Decision || q.CompleteOnly && (v.Status != "matched" || v.Partial == nil || *v.Partial) {
			continue
		}
		p.Total++
		if p.Total > q.Offset && len(p.Checks) < q.Limit {
			p.Checks = append(p.Checks, v)
			shown[v.Left], shown[v.Right] = true, true
		}
	}
	for _, s := range r.Sources {
		if shown[s.Capture] {
			p.Sources = append(p.Sources, ExpansionRef{Capture: s.Capture, Portal: s.Portal, Dataset: s.Dataset, Kind: s.Kind, Rows: s.Rows, Pages: s.Pages, Total: s.Total, Complete: s.Complete, Stop: s.Stop})
		}
	}
	if n := q.Offset + len(p.Checks); n < p.Total {
		p.NextOffset = &n
	}
	b, err := json.Marshal(p)
	if err != nil || len(b)+100 > 512<<10 {
		return ExpansionPage{}, fail("budget_exceeded", "reduce expansion page size")
	}
	p.SHA256 = snapshot.Hash(b)
	return p, ctx.Err()
}
