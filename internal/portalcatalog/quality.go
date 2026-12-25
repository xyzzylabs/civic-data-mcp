package portalcatalog

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Quality is a screening receipt, never automatic approval for an analysis.
type Quality struct {
	Version       string                         `json:"version"`
	Decision      string                         `json:"decision" jsonschema:"blocked, needs_review or candidate_for_review. No state certifies research validity."`
	Reasons       []string                       `json:"reasons"`
	Left          QualitySide                    `json:"left"`
	Right         QualitySide                    `json:"right"`
	Relationship  QualityRelationship            `json:"relationship"`
	Compatibility portaljoin.CompatibilityResult `json:"compatibility"`
	Note          string                         `json:"note"`
	ResultSHA256  string                         `json:"result_sha256,omitempty"`
}

type QualitySide struct {
	Portal           string                      `json:"portal"`
	DatasetID        string                      `json:"dataset_id"`
	Publisher        string                      `json:"publisher,omitempty"`
	DatasetURL       string                      `json:"dataset_url,omitempty"`
	Updated          string                      `json:"publisher_updated,omitempty"`
	Mode             string                      `json:"mode"`
	Offset           int                         `json:"initial_offset"`
	Rows             int                         `json:"rows"`
	Complete         bool                        `json:"complete_query"`
	More             bool                        `json:"more"`
	Total            *int                        `json:"publisher_total,omitempty" jsonschema:"When available, the total for this query, including any publisher filters."`
	Duplicates       int                         `json:"duplicate_rows" jsonschema:"Extra equal projected rows after native history deduplication, if any. Equal projections may refer to different observations."`
	NativeDuplicates int                         `json:"native_duplicates,omitempty"`
	Filtered         bool                        `json:"filtered"`
	Projected        bool                        `json:"projected"`
	DataPages        int                         `json:"data_pages"`
	Review           portaljoin.Review           `json:"review"`
	Calendar         *portaljoin.QualityCalendar `json:"calendar,omitempty"`
	Sources          []QualitySource             `json:"sources"`
	Risks            []string                    `json:"risks"`
}
type QualitySource struct {
	Role          string `json:"role"`
	URL           string `json:"url"`
	ResolvedURL   string `json:"resolved_url,omitempty"`
	AccessDate    string `json:"access_date"`
	SHA256        string `json:"sha256"`
	ExtractSHA256 string `json:"extract_sha256,omitempty"`
}
type QualityRelationship struct {
	Independence          string   `json:"independence" jsonschema:"shared_evidence or unknown. Neither state establishes independent observations."`
	SamePortal            bool     `json:"same_portal"`
	SameDataset           bool     `json:"same_dataset"`
	SamePublisher         bool     `json:"same_publisher_label"`
	SameTable             bool     `json:"same_idescat_table,omitempty"`
	SharedDataURL         bool     `json:"shared_data_url"`
	SharedDataDigests     []string `json:"shared_data_sha256"`
	SharedMetadataDigests []string `json:"shared_metadata_sha256"`
	SharedCountDigests    []string `json:"shared_count_sha256"`
}

func AssessQuality(ctx context.Context, root string, q portaljoin.Request) (Quality, error) {
	for _, in := range []portaljoin.Input{q.Left, q.Right} {
		if in.SnapshotID != "" || in.TableID != "" || in.TableIDs != nil || (in.SampleID != "" && (in.CaptureIDs != nil || in.FullCube)) || (in.SampleID == "" && len(in.CaptureIDs) == 0) {
			return Quality{}, fail("invalid_request", "assess verified portal captures, full Idescat cubes or sample IDs")
		}
	}
	if q.Grain == "" || (q.PairRadiusM == 0 && q.SpatialPredicate == "" && !q.SameMunicipality) || q.UniquePairs {
		return Quality{}, fail("invalid_request", "supply two distinct inputs, grain and at least one spatial or municipal predicate")
	}
	check, err := portaljoin.CheckCompatibility(ctx, root, portaljoin.CompatibilityRequest{Request: q, Mode: "exact"})
	if err != nil {
		return Quality{}, err
	}
	inputs, err := portaljoin.InspectQuality(ctx, root, q, check)
	if err != nil {
		return Quality{}, err
	}
	out := summarizeQuality(inputs, check)
	b, err := json.Marshal(out)
	if err != nil || len(b)+100 > 512<<10 {
		return Quality{}, fail("budget_exceeded", "quality receipt exceeds the 512 KiB output budget")
	}
	if err = ctx.Err(); err != nil {
		return Quality{}, err
	}
	out.ResultSHA256 = snapshot.Hash(b)
	return out, nil
}

func summarizeQuality(in [2]portaljoin.QualityInput, check portaljoin.CompatibilityResult) Quality {
	out := Quality{Version: "join-quality/v1", Compatibility: check,
		Note: "Complete describes this query only. Calendar coverage combines eligible rows across locations. Absent labels need not be missing observations. Check lineage, clocks, units, boundary editions and the intended population before analysis. No automatic research approval. Publisher text is untrusted."}
	out.Left = qualitySide(in[0], check.Left)
	out.Right = qualitySide(in[1], check.Right)
	annualOnly := false
	for i, side := range []*QualitySide{&out.Left, &out.Right} {
		if in[i].BlockSubannual(check.Request.Grain) {
			annualOnly = true
			side.Risks = append(side.Risks, "annual_precision_only")
			slices.Sort(side.Risks)
			side.Review.Cautions = append(side.Review.Cautions, "The API day and month order is ambiguous. Only annual precision is supported for research screening.")
		}
	}
	rel := relationship(out.Left, out.Right)
	out.Relationship = rel
	reasons := append([]string{}, out.Left.Risks...)
	reasons = append(reasons, out.Right.Risks...)
	if rel.SameDataset {
		reasons = append(reasons, "same_dataset")
	}
	if rel.SameTable {
		reasons = append(reasons, "same_idescat_table")
	}
	if rel.SamePublisher {
		reasons = append(reasons, "same_publisher")
	}
	if rel.SharedDataURL {
		reasons = append(reasons, "shared_data_url")
	}
	if len(rel.SharedDataDigests) > 0 {
		reasons = append(reasons, "shared_data")
	}
	if len(rel.SharedMetadataDigests) > 0 {
		reasons = append(reasons, "shared_metadata")
	}
	if check.SharedSource && len(rel.SharedDataDigests)+len(rel.SharedMetadataDigests)+len(rel.SharedCountDigests) == 0 {
		reasons = append(reasons, "unresolved_shared_response")
	}
	if check.MatchedBuckets != nil && *check.MatchedBuckets == 1 {
		reasons = append(reasons, "single_matched_bucket")
	}
	if check.Cardinality != "" && check.Cardinality != "one_to_one" {
		reasons = append(reasons, check.Cardinality)
	}
	switch {
	case check.Status != "matched" || check.TotalPairs == nil || *check.TotalPairs == 0:
		out.Decision = "blocked"
		reasons = append(reasons, check.Status)
	case annualOnly:
		out.Decision = "blocked"
	case len(reasons) > 0:
		out.Decision = "needs_review"
	default:
		out.Decision = "candidate_for_review"
	}
	slices.Sort(reasons)
	out.Reasons = slices.Compact(reasons)
	return out
}

// A projection limited to join axes only establishes key coverage.
// Additional columns still need a separate measurement and unit review.
func onlyAxes(columns []string, check *portaljoin.CompatibilitySide) bool {
	if len(columns) == 0 || check == nil {
		return false
	}
	for _, col := range columns {
		if !slices.ContainsFunc([]*portaljoin.Candidate{check.Time, check.Space, check.Municipality}, func(c *portaljoin.Candidate) bool {
			return c != nil && slices.Contains(c.Fields, col)
		}) {
			return false
		}
	}
	return true
}

func qualitySide(input portaljoin.QualityInput, check *portaljoin.CompatibilitySide) QualitySide {
	s := input.Scope
	d := input.Dataset
	out := QualitySide{
		Portal: s.Portal, DatasetID: s.DatasetID, Publisher: d.Publisher, DatasetURL: d.URL, Updated: d.Updated, Mode: s.Mode,
		Offset: s.Query.Offset, Rows: s.Rows, Complete: s.Complete, More: s.More, Total: s.Total, Duplicates: input.Duplicates,
		Projected: len(s.Query.Columns) > 0, Filtered: len(s.Query.Filters) > 0 || s.Query.PreferredMunicipality != "",
		Review: input.Review, Calendar: input.Calendar, Risks: []string{}, Sources: []QualitySource{},
	}
	add := func(code string) { out.Risks = append(out.Risks, code) }
	if !out.Complete {
		add("partial_query")
	}
	if out.Total != nil && (out.Rows > *out.Total || out.Complete && out.Rows != *out.Total) {
		add("inconsistent_total")
	}
	if out.Duplicates != 0 {
		add("duplicate_projection")
	}
	if strings.TrimSpace(d.Publisher) == "" {
		add("unknown_publisher")
	}
	if s.IdescatSelection != nil && s.IdescatSelection.Broader {
		add("broader_territory")
	}
	if onlyAxes(s.Query.Columns, check) || s.Portal == "idescat" && out.Projected && !slices.Contains(s.Query.Columns, "value") {
		add("keys_only")
	}
	if check != nil {
		if check.EligibleRows < out.Rows {
			add("excluded_rows")
		}
		if check.UnmatchedRows > 0 {
			add("unmatched_rows")
		}
		if len(check.Cautions) > 0 || check.Time != nil && check.Time.ExplicitOnly {
			add("field_review")
		}
	}
	if out.Review.Manual || len(out.Review.Cautions) > 0 {
		add("field_review")
	}
	if c := out.Calendar; c != nil {
		if c.Precision != c.Grain {
			add("coarsened_time")
		}
		if c.Absent != nil && *c.Absent > 0 {
			add("absent_buckets")
		}
		if c.Observed == 1 {
			add("single_bucket")
		}
	}
	if h := s.History; h != nil {
		out.Review.Cautions = append(out.Review.Cautions, h.Cautions...)
		out.NativeDuplicates = h.Duplicates
		if h.Duplicates > 0 {
			add("repeated_native_ids")
		}
		offset := 0
		mixed := h.Resources != 1
		for _, p := range input.HistoryPages {
			if p.Recovered > 0 {
				add("recovered_coordinates")
			}
			if p.Query.Order == "count" {
				continue
			}
			if p.Query.Order != "source" || p.Query.Offset != offset || p.Query.ResourceID != "" {
				mixed = true
			}
			offset += p.Rows
		}
		if mixed {
			add("mixed_history")
		}
	}
	addQualitySources(&out, input)
	slices.Sort(out.Risks)
	out.Risks = slices.Compact(out.Risks)
	return out
}

// Adapters emit the descriptive document before the row response. Some
// national feeds and explicit Idescat divisions have only the data response.
// Count receipts are separate because equal totals can have identical bytes.
func responseRole(mode string, index, n int) string {
	if mode == "socrata_counts" && index == n-1 {
		return "count"
	}
	if mode == "socrata_counts" {
		n--
	}
	if index != n-1 {
		return "metadata"
	}
	return "data"
}

func addQualitySources(out *QualitySide, in portaljoin.QualityInput) {
	scope := in.Scope
	seen := map[QualitySource]bool{}
	appendSource := func(role string, src portals.Source) {
		s := QualitySource{Role: role, URL: src.URL, ResolvedURL: src.ResolvedURL, AccessDate: src.AccessDate, SHA256: src.SHA256}
		if src.Extract != nil {
			s.ExtractSHA256 = src.Extract.SHA256
		}
		if role == "data" {
			out.DataPages++
		}
		if !seen[s] {
			out.Sources = append(out.Sources, s)
			seen[s] = true
		}
	}
	for _, p := range scope.Pages {
		for i, s := range p.Sources {
			appendSource(responseRole(scope.Mode, i, len(p.Sources)), s)
		}
	}
	for i, s := range scope.SampleSources {
		role := "data"
		if i == 0 {
			role = "metadata"
		} else if i <= len(in.HistoryPages) && in.HistoryPages[i-1].Query.Order == "count" {
			role = "count"
		}
		appendSource(role, s)
	}
	if out.DataPages <= 1 {
		return
	}
	switch scope.Mode {
	case "csv", "json", "geojson", "jsonstat_cells", "diba_arcgis":
		// The join loader has already verified that the backing data bytes match.
	default:
		out.Risks = append(out.Risks, "live_pagination")
	}
	if scope.Mode == "ods_records" || scope.Mode == "diba_cido" || scope.Mode == "diba_rest" {
		out.Risks = append(out.Risks, "publisher_order")
	}
	first := ""
	for _, src := range out.Sources {
		if src.Role != "metadata" {
			continue
		}
		hash := src.SHA256
		if src.ExtractSHA256 != "" {
			hash = src.ExtractSHA256
		}
		if first != "" && hash != first {
			out.Risks = append(out.Risks, "metadata_changed")
		}
		first = hash
	}
}

func relationship(a, b QualitySide) QualityRelationship {
	r := QualityRelationship{Independence: "unknown", SamePortal: a.Portal == b.Portal,
		SameDataset:       a.Portal == b.Portal && a.DatasetID == b.DatasetID,
		SamePublisher:     strings.TrimSpace(a.Publisher) != "" && strings.EqualFold(strings.TrimSpace(a.Publisher), strings.TrimSpace(b.Publisher)),
		SharedDataDigests: []string{}, SharedMetadataDigests: []string{}, SharedCountDigests: []string{}}
	if r.SamePortal && a.Portal == "idescat" {
		key := func(id string) string {
			if strings.Count(id, "/") == 3 {
				return id[:strings.LastIndexByte(id, '/')]
			}
			return id
		}
		r.SameTable = key(a.DatasetID) == key(b.DatasetID)
	}
	for _, l := range a.Sources {
		for _, v := range b.Sources {
			if l.Role != v.Role {
				continue
			}
			if l.Role == "data" && (l.URL != "" && (l.URL == v.URL || l.URL == v.ResolvedURL) || l.ResolvedURL != "" && (l.ResolvedURL == v.URL || l.ResolvedURL == v.ResolvedURL)) {
				r.SharedDataURL = true
			}
			if l.SHA256 == "" || l.SHA256 != v.SHA256 {
				continue
			}
			switch l.Role {
			case "metadata":
				r.SharedMetadataDigests = append(r.SharedMetadataDigests, l.SHA256)
			case "count":
				r.SharedCountDigests = append(r.SharedCountDigests, l.SHA256)
			case "data":
				r.SharedDataDigests = append(r.SharedDataDigests, l.SHA256)
			}
		}
	}
	for _, p := range []*[]string{&r.SharedDataDigests, &r.SharedMetadataDigests, &r.SharedCountDigests} {
		slices.Sort(*p)
		*p = slices.Compact(*p)
	}
	if r.SameDataset || r.SameTable || r.SharedDataURL || len(r.SharedDataDigests) > 0 {
		r.Independence = "shared_evidence"
	}
	return r
}
