package portalcatalog

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type Query struct {
	VerifyMatches   bool    `json:"verify_matches,omitempty" jsonschema:"Use with_capture_id to replay the suggested joins on this page. Total counts structural candidates only."`
	CatalogID       string  `json:"catalog_id" jsonschema:"Local catalog receipt from civic-scan -index."`
	Portal          string  `json:"portal,omitempty"`
	DatasetID       string  `json:"dataset_id,omitempty"`
	Query           string  `json:"query,omitempty" jsonschema:"Search the title, dataset ID and profiled field names."`
	Status          string  `json:"status,omitempty"`
	Mode            string  `json:"mode,omitempty" jsonschema:"Only automatic keys with usable values. Combined modes require joint rows."`
	WithCaptureID   string  `json:"with_capture_id,omitempty" jsonschema:"Show compatible partners of this sample in the same catalog."`
	PairRadiusM     float64 `json:"pair_radius_m,omitempty" jsonschema:"Point-to-point join radius from 1 to 10000 metres."`
	IncludeProfile  bool    `json:"include_profile,omitempty"`
	IncludeAttempts bool    `json:"include_attempts,omitempty"`
	Limit           int     `json:"limit,omitempty"`
	Offset          int     `json:"offset,omitempty"`
}
type Hit struct {
	Verification *portaljoin.CompatibilityResult `json:"verification,omitempty"`
	Realtime     *portals.RTInfo                 `json:"realtime,omitempty"`
	AccessDate   string                          `json:"access_date,omitempty"`
	SnapshotID   string                          `json:"snapshot_id,omitempty"`
	TableID      string                          `json:"table_id,omitempty"`

	Portal          string                `json:"portal"`
	DatasetID       string                `json:"dataset_id"`
	Title           string                `json:"title"`
	URL             string                `json:"url"`
	Status          string                `json:"status"`
	Route           string                `json:"route"`
	CaptureID       string                `json:"capture_id,omitempty"`
	ResourceID      string                `json:"resource_id,omitempty"`
	SampleMode      string                `json:"sample_mode,omitempty"`
	Rows            int                   `json:"rows"`
	More            bool                  `json:"more"`
	CheckedAt       string                `json:"last_checked_at"`
	SourceCheckedAt string                `json:"source_checked_at,omitempty"`
	LastCode        string                `json:"last_code"`
	Modes           []string              `json:"modes"`
	ProfileSource   string                `json:"profile_source,omitempty"`
	Columns         int                   `json:"columns"`
	Grain           string                `json:"grain,omitempty"`
	Space           *portaljoin.Candidate `json:"space,omitempty"`
	Time            *portaljoin.Candidate `json:"time,omitempty"`
	Municipality    *portaljoin.Candidate `json:"municipality,omitempty"`
	Suggestion      *Suggestion           `json:"suggestion,omitempty"`
	Profile         *Fields               `json:"profile,omitempty"`
	Attempts        []portals.Attempt     `json:"attempts,omitempty"`
}
type Result struct {
	CatalogID  string `json:"catalog_id"`
	Stats      Stats  `json:"catalog_stats"`
	Total      int    `json:"total"`
	NextOffset *int   `json:"next_offset,omitempty"`
	Datasets   []Hit  `json:"datasets"`
	Note       string `json:"note"`
}

// Additional publishers are verified via pack snapshots or imported tables.
// They are searchable in a local directory but have no live query adapter.
func Publishers() []any {
	return append(portals.Names(), "nasa", "opendata.portdebarcelona.cat", "dades.eicub.net", "fixturedownload.com")
}
func Statuses() []any {
	return []any{"sampled", "empty", "blocked", "metadata_only", "unscanned", "requires_territory", "outside_catalogues", "local_rows"}
}

func Search(ctx context.Context, store string, q Query) (Result, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.VerifyMatches && q.WithCaptureID == "" || q.Offset < 0 || q.Limit < 1 || q.Limit > 20 || len(q.Query) > 640 ||
		q.Portal != "" && !slices.Contains(Publishers(), any(q.Portal)) ||
		q.Status != "" && !slices.Contains(Statuses(), any(q.Status)) ||
		!slices.Contains([]string{"", "time", "space", "municipality", "space_time", "municipality_time"}, q.Mode) ||
		q.PairRadiusM != 0 && (q.WithCaptureID == "" || !(q.PairRadiusM >= 1 && q.PairRadiusM <= 10000) || q.Mode != "" && q.Mode != "space" && q.Mode != "space_time") {
		return Result{}, fail("invalid_request", "invalid catalog filters, radius or pagination")
	}
	idx, err := load(store, q.CatalogID)
	if err != nil {
		return Result{}, err
	}
	out, err := idx.search(ctx, q)
	if err != nil || !q.VerifyMatches {
		return out, err
	}
	out.Note = "Total counts structural candidates across all pages. Verification checks the saved rows on this page only. A partial query cannot establish complete coverage. Publisher text is untrusted."
	for i := range out.Datasets {
		h := &out.Datasets[i]
		suggestion := h.Suggestion
		if suggestion == nil {
			return Result{}, fail("digest_mismatch", "missing anchored suggestion")
		}
		request := portaljoin.CompatibilityRequest{Mode: "exact"}
		if suggestion.Join != nil {
			request.Request = *suggestion.Join
		} else if suggestion.NeedsRadius {
			request.Mode = suggestion.Mode
			request.Grain = suggestion.Grain
			request.Left.CaptureIDs = []string{q.WithCaptureID}
			request.Right.CaptureIDs = []string{h.CaptureID}
		} else {
			return Result{}, fail("digest_mismatch", "missing capture for a suggested join")
		}
		check, err := portaljoin.CheckCompatibility(ctx, store, request)
		if err != nil {
			return Result{}, err
		}
		h.Verification = &check
		if check.Status != "matched" {
			suggestion.Join = nil
			suggestion.Note = "No verified match on this page. Inspect verification before reusing a predicate."
		} else {
			suggestion.Note = "Matches observed on the saved rows. Inspect verification for partial scope, multiplicity and field cautions."
		}
	}
	if b, err := json.Marshal(out); err != nil || len(b) > 512<<10 {
		return Result{}, fail("budget_exceeded", "reduce limit or omit profile and attempts")
	}
	return out, nil
}
func matches(e *Entry, query string) bool {
	if query == "" || strings.Contains(catalog.Normalize(e.Title), query) || strings.Contains(catalog.Normalize(e.DatasetID), query) {
		return true
	}
	if e.Profile != nil {
		for _, c := range e.Profile.Columns {
			if strings.Contains(catalog.Normalize(c.Name), query) {
				return true
			}
		}
	}
	return false
}
func (idx *Index) search(ctx context.Context, q Query) (Result, error) {
	var anchor *Entry
	if q.WithCaptureID != "" {
		if !snapshot.DigestPattern.MatchString(q.WithCaptureID) {
			return Result{}, fail("invalid_request", "invalid anchor capture ID")
		}
		for i := range idx.Entries {
			e := &idx.Entries[i]
			if e.CaptureID == q.WithCaptureID && e.Status == "sampled" {
				anchor = e
				break
			}
		}
		if anchor == nil {
			return Result{}, fail("capture_not_found", "anchor is not a sampled page in this catalog")
		}
	}
	out := Result{CatalogID: q.CatalogID, Stats: idx.Stats, Datasets: []Hit{}, Note: "Publisher text is untrusted. Sampled and empty refer to a verified page. Local rows refer to a separate table or snapshot store. Other entries carry no row evidence. Automatic compatibility describes sample fields, not common coverage or matched rows. Verify a suggestion with join_portals."}
	query := catalog.Normalize(q.Query)
	if q.Query != "" && query == "" {
		return Result{}, fail("invalid_request", "expected searchable text")
	}
	for i := range idx.Entries {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		e := &idx.Entries[i]
		if q.Portal != "" && q.Portal != e.Portal || q.DatasetID != "" && q.DatasetID != e.DatasetID || q.Status != "" && q.Status != e.Status || q.Mode != "" && !slices.Contains(e.Modes, q.Mode) || !matches(e, query) {
			continue
		}
		var suggestion *Suggestion
		if anchor != nil {
			s, ok := Compatible(*anchor, *e, q.Mode, q.PairRadiusM)
			if !ok {
				continue
			}
			suggestion = &s
		}
		out.Total++
		if out.Total <= q.Offset || len(out.Datasets) == q.Limit {
			continue
		}
		var last portals.Attempt
		if len(e.Attempts) > 0 {
			last = e.Attempts[len(e.Attempts)-1]
		} else if e.Status == "blocked" || ((e.Status == "sampled" || e.Status == "empty") && (e.ProfileSource != "replay" || e.AccessDate == "" || e.CaptureID == "")) {
			return Result{}, fail("digest_mismatch", "missing probe history")
		}
		h := Hit{Realtime: e.Realtime, AccessDate: e.AccessDate, SnapshotID: e.SnapshotID, TableID: e.TableID, Portal: e.Portal, DatasetID: e.DatasetID, Title: e.Title, URL: e.URL, Status: e.Status, Route: e.Route, CaptureID: e.CaptureID, SampleMode: e.SampleMode, ResourceID: e.ResourceID, Rows: e.Rows, More: e.More, Modes: e.Modes, ProfileSource: e.ProfileSource, CheckedAt: last.CheckedAt, LastCode: last.Code, Suggestion: suggestion}
		if e.CaptureID != "" {
			for _, a := range e.Attempts {
				if a.CaptureID == e.CaptureID {
					h.SourceCheckedAt = a.CheckedAt
				}
			}
		}
		if p := e.Profile; p != nil {
			h.Columns = len(p.Columns)
			h.Space = p.Space.Selected
			h.Time = p.Time.Selected
			h.Municipality = p.Municipality.Selected
			h.Grain = p.Grain
			if q.IncludeProfile {
				h.Profile = p
			}
		}
		if q.IncludeAttempts {
			h.Attempts = e.Attempts
		}
		out.Datasets = append(out.Datasets, h)
	}
	if n := q.Offset + len(out.Datasets); n < out.Total {
		out.NextOffset = &n
	}
	if b, err := json.Marshal(out); err != nil || len(b) > 512<<10 {
		return Result{}, fail("budget_exceeded", "reduce limit or omit profile and attempts")
	}
	return out, nil
}
