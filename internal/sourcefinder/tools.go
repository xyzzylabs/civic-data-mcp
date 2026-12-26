// Package sourcefinder reconciles public visual briefs with saved records and
// optionally checks missing subjects on reviewed metadata routes.
package sourcefinder

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type Need struct {
	Key        string `json:"key" jsonschema:"Unique local label. Never sent to a publisher."`
	Query      string `json:"query" jsonschema:"Public keywords. Include a year as a word to look for a mention."`
	Place      string `json:"place,omitempty" jsonschema:"Extra public place words. Uses ICGC spatial coverage."`
	Archive    string `json:"archive,omitempty" jsonschema:"Optional preferred record archive. Requires identifier. Other records remain alternatives."`
	Identifier string `json:"identifier,omitempty" jsonschema:"Pair with archive to reconcile an exact local identity. Never sent as a search term."`
}
type Request struct {
	Needs []Need `json:"needs" jsonschema:"One to four independent subjects."`
	Limit int    `json:"limit,omitempty" jsonschema:"Candidates per subject and search results per publisher. Default 5, max 8."`
}
type OnlineRequest struct {
	Request
	Publishers    []string `json:"publishers,omitempty" jsonschema:"Online discovery only. Defaults to icgc, mdc and commons. Local matching still covers all saved archives."`
	Collection    string   `json:"collection,omitempty" jsonschema:"Optional collection for ICGC keyword searches only."`
	MDCCollection string   `json:"mdc_collection,omitempty" jsonschema:"Optional MDC collection, for example afceccf for photographs."`
	DryRun        bool     `json:"dry_run,omitempty" jsonschema:"Preview public routes without fetching or writing."`
	Alternatives  bool     `json:"alternatives,omitempty" jsonschema:"Also look up public leads for subjects with saved text matches. Exact saved identities are always skipped."`
	Refresh       bool     `json:"refresh,omitempty" jsonschema:"Recheck saved metadata routes for unresolved subjects."`
}
type Candidate struct {
	Archive    string                `json:"archive"`
	Identifier string                `json:"identifier"`
	Title      string                `json:"title"`
	RecordURL  string                `json:"record_url,omitempty"`
	WorkDate   string                `json:"work_date,omitempty"`
	Metadata   string                `json:"metadata_capture_id"`
	Access     string                `json:"metadata_access_date"`
	Status     string                `json:"status"`
	License    string                `json:"license,omitempty"`
	Reason     string                `json:"reason,omitempty"`
	Match      string                `json:"match"`
	Origin     string                `json:"origin"`
	Image      string                `json:"image_capture_id,omitempty"`
	SHA        string                `json:"sha256,omitempty"`
	Width      int                   `json:"width,omitempty"`
	Height     int                   `json:"height,omitempty"`
	Inspect    *archiveimage.Search  `json:"inspect_request,omitempty"`
	Preview    *archiveimage.Capture `json:"capture_preview,omitempty"`
}
type Attempt struct {
	Archive string `json:"archive"`
	URL     string `json:"url"`
	Status  string `json:"status"`
	ID      string `json:"metadata_capture_id,omitempty"`
	Count   int    `json:"records"`
	Error   string `json:"error_code,omitempty"`
}
type Row struct {
	Key        string      `json:"key"`
	Status     string      `json:"status"`
	Total      int         `json:"total_candidates"`
	Candidates []Candidate `json:"candidates"`
	Attempts   []Attempt   `json:"attempts,omitempty"`
}
type Selection struct {
	Images  map[string]string `json:"images,omitempty"`
	Missing []string          `json:"missing_keys,omitempty"`
}
type Report struct {
	Rows       []Row     `json:"rows"`
	Ready      int       `json:"ready"`
	Requests   int       `json:"requests"`
	Incomplete bool      `json:"incomplete_search"`
	DryRun     bool      `json:"dry_run,omitempty"`
	Package    Selection `json:"selection" jsonschema:"Only explicit record matches backed by a verified image. Resolve missing_keys before building a strict package."`
	Note       string    `json:"note"`
}

const note = "Local records and bounded publisher pages only. Words and years are leads, not verified event dates. Review alternatives and untrusted publisher text. Use capture_archive_image explicitly after preview. Eligibility checks saved terms, not publication clearance."

var label = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")

func rules(_ string, s *jsonschema.Schema) {
	one, four, eight, words, id := 1, 4, 8.0, 160, 270
	needs := s.Properties["needs"]
	needs.Type, needs.Types, needs.MinItems, needs.MaxItems = "array", nil, &one, &four
	p := needs.Items.Properties
	p["key"].Pattern = label.String()
	p["query"].MaxLength, p["place"].MaxLength, p["identifier"].MaxLength = &words, &words, &id
	p["archive"].Enum = []any{"icgc", "commons", "mdc"}
	s.Properties["limit"].Maximum = &eight
	if a := s.Properties["publishers"]; a != nil {
		three := 3
		a.Type, a.Types, a.MinItems, a.MaxItems, a.UniqueItems = "array", nil, &one, &three, true
		a.Items.Enum = []any{"icgc", "mdc", "commons"}
	}
}

func Offline() module.Tool {
	return contracts.Contextual("find_missing_sources", "Match up to four visual needs against verified local archive descriptions and image files. Only an explicit archive and identifier with a verified image go into selection. No network.", func(ctx context.Context, root string, q Request) (Report, error) {
		return run(ctx, root, OnlineRequest{Request: q}, nil)
	}, rules)
}
func Online() module.Tool {
	return contracts.Contextual("search_missing_sources", "For missing visual materials, search saved archives then ICGC, MDC and Commons. Save bounded public metadata including one ICGC detail per unresolved need. No media. Use dry_run first.", func(ctx context.Context, root string, q OnlineRequest) (Report, error) {
		return run(ctx, root, q, archiveimage.Discover)
	}, rules)
}

func invalid(s string) error { return &snapshot.Error{Code: "invalid_request", Message: s} }

// Check every request before reading the inventory or sending any terms.
func (q *OnlineRequest) validate(ctx context.Context, online bool) error {
	if q.Limit == 0 {
		q.Limit = 5
	}
	if online && len(q.Publishers) == 0 {
		q.Publishers = []string{"icgc", "mdc", "commons"}
	}
	seen := map[string]bool{}
	if len(q.Needs) < 1 || len(q.Needs) > 4 || q.Limit < 1 || q.Limit > 8 {
		return invalid("expected 1 to 4 needs and limit 1 to 8")
	}
	for _, n := range q.Needs {
		if !label.MatchString(n.Key) || seen[n.Key] || catalog.Normalize(n.Query) == "" || n.Place != "" && catalog.Normalize(n.Place) == "" || strings.TrimSpace(n.Query) != n.Query || strings.TrimSpace(n.Place) != n.Place {
			return invalid("expected unique short keys and plain public words")
		}
		seen[n.Key] = true
		if n.Archive != "" || n.Identifier != "" {
			if n.Archive == "" || n.Identifier == "" {
				return invalid("pair archive with identifier")
			}
			if _, err := preview(ctx, archiveimage.Search{Archive: n.Archive, Identifier: n.Identifier}); err != nil {
				return err
			}
		}
		for _, a := range []string{"icgc", "mdc", "commons"} {
			if _, err := preview(ctx, q.route(n, a)); err != nil {
				return err
			}
		}
	}
	if q.MDCCollection != "" && !slices.Contains(q.Publishers, "mdc") {
		return invalid("mdc_collection requires mdc")
	}
	if q.Collection != "" && !slices.Contains(q.Publishers, "icgc") {
		return invalid("collection requires icgc")
	}
	return nil
}

func run(ctx context.Context, root string, q OnlineRequest, fetch discover) (Report, error) {
	var out Report
	if fetch != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, searchBudget)
		defer cancel()
	}
	if err := q.validate(ctx, fetch != nil); err != nil {
		return out, err
	}
	pages, err := archiveimage.Inventory(ctx, root)
	if err != nil {
		return out, err
	}
	bank, err := descriptions(ctx, root, q.Needs)
	if err != nil {
		return out, err
	}
	s := newSession(pages, fetch)
	steps := make([][]Attempt, len(q.Needs))
	if fetch != nil {
		for i, n := range q.Needs {
			if err := ctx.Err(); err != nil {
				return Report{}, err
			}
			rows := match(n, s.pages, bank[i], s.locations(), s.hits[i])
			if (n.Archive != "" || !q.Alternatives) && isSaved(n, rows) {
				continue
			}
			if err := s.search(ctx, root, q, n, i, &steps[i]); err != nil {
				return Report{}, err
			}
		}
	}
	// Reconcile all needs again. Later searches may have supplied new evidence
	// or contradicted a license that appeared usable in an earlier result.
	loc := s.locations()
	out = Report{Note: note, DryRun: q.DryRun, Requests: s.requests, Incomplete: s.incomplete, Package: Selection{Images: map[string]string{}}}
	for i, n := range q.Needs {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		candidates := match(n, s.pages, bank[i], loc, s.hits[i])
		status := state(n, candidates, q.Limit, steps[i])
		if status == "ready" {
			out.Ready++
			out.Package.Images[n.Key] = candidates[0].Image
		} else {
			out.Package.Missing = append(out.Package.Missing, n.Key)
		}
		out.Rows = append(out.Rows, Row{Key: n.Key, Status: status, Total: len(candidates), Candidates: candidates[:min(len(candidates), q.Limit)], Attempts: steps[i]})
	}
	if b, err := json.Marshal(out); err != nil || len(b) > 512<<10 {
		return Report{}, &snapshot.Error{Code: "budget_exceeded", Message: "reduce needs or limit"}
	}
	return out, nil
}
