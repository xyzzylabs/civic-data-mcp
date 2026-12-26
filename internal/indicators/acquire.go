package indicators

import (
	"context"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

type AcquireQuery struct {
	FindQuery
	DryRun   bool `json:"dry_run,omitempty" jsonschema:"Preview the first missing page per candidate without fetching or writing."`
	MaxPages int  `json:"max_pages,omitempty" jsonschema:"Budget for new pages across candidates. Default 8, maximum 16. At most 8 pages per source including saved pages."`
}

type AcquiredPage struct {
	SourceID string `json:"source_id"`
	portals.ExpansionReceipt
}

type Acquisition struct {
	Standalone      *VerifiedCandidate `json:"standalone,omitempty"`
	Version         string             `json:"version"`
	Request         AcquireQuery       `json:"request"`
	Status          string             `json:"status"`
	Reasons         []string           `json:"reasons"`
	PreviousStatus  string             `json:"previous_status"`
	PreviousReasons []string           `json:"previous_reasons,omitempty"`
	PreviousDigest  string             `json:"previous_result_sha256"`
	Measurement     string             `json:"measurement,omitempty"`
	Place           string             `json:"place,omitempty"`
	Pages           []AcquiredPage     `json:"pages" jsonschema:"Preview or data receipts for missing pages only. A staged sample ID is not a saved sample unless installation succeeded."`
	Fetched         int                `json:"fetched"`
	Installed       int                `json:"installed"`
	Reused          int                `json:"reused"`
	FailureCode     string             `json:"failure_code,omitempty"`
	Result          FoundSource        `json:"result" jsonschema:"Exact offline find_source report after installation, otherwise the original local result."`
	SelectedID      string             `json:"selected_source_id,omitempty"`
	Digest          string             `json:"result_sha256,omitempty"`
}

func AcquireTool(lib []regions.Pack, engine *portals.Engine) module.Tool {
	run := func(ctx context.Context, root string, q AcquireQuery) (Acquisition, error) {
		return library(lib).acquire(ctx, root, q, engine.StageOne, time.Now)
	}
	return contracts.Contextual("acquire_source", "Acquire missing public aggregate pages, verify and save locally. Rerun find_source and select_source for comparable candidates. A single verified sample requires review. Use dry_run first to inspect public URLs. No refresh of complete queries.", run, func(name string, s *jsonschema.Schema) {
		findRules(name, s)
		low, high := 1., 16.
		s.Properties["max_pages"].Minimum, s.Properties["max_pages"].Maximum = &low, &high
	})
}

func (o Acquisition) finish(reason string) (Acquisition, error) {
	o.Status, o.Reasons, o.SelectedID = o.Result.Status, o.Result.Reasons, o.Result.SelectedID
	if reason != "" {
		o.Status, o.Reasons, o.SelectedID = "review_required", []string{reason}, ""
	} else if o.Request.DryRun && len(o.Pages) > 0 {
		o.Status, o.Reasons = "planned", []string{}
	}
	digest, err := seal(o)
	o.Digest = digest
	return o, err
}

// Keep competing writers in this process from planning against the same
// partial inventory. Existing immutable files are never replaced.
var acquiring = make(chan struct{}, 1)

func (e library) acquire(ctx context.Context, root string, q AcquireQuery, download stagePage, now func() time.Time) (Acquisition, error) {
	if q.MaxPages < 0 || q.MaxPages > 16 {
		return Acquisition{}, invalid("max_pages must be between 1 and 16")
	}
	if q.MaxPages == 0 {
		q.MaxPages = 8
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	select {
	case <-ctx.Done():
		return Acquisition{}, ctx.Err()
	case acquiring <- struct{}{}:
		defer func() { <-acquiring }()
	}
	entries, inventory, err := e.loadFind(ctx, root, &q.FindQuery)
	if err != nil {
		return Acquisition{}, err
	}
	before, err := e.findSaved(ctx, root, q.FindQuery, entries, inventory)
	if err != nil {
		return Acquisition{}, err
	}
	o := Acquisition{
		Version: "acquire-source/v1", Request: q, Result: before, Pages: []AcquiredPage{},
		PreviousStatus: before.Status, PreviousReasons: before.Reasons, PreviousDigest: before.Digest,
		Measurement: before.Measurement, Place: before.Place,
	}
	if before.Selection != nil && !slices.Contains(before.Reasons, "partial_query") {
		for _, c := range before.Selection.Request.Candidates {
			o.Reused += len(c.IDs)
		}
		return o.finish("")
	}
	day := now().UTC().Format(time.DateOnly)
	intent, plans, why, err := e.planAcquisition(ctx, root, q.FindQuery, entries, inventory, day)
	if err != nil {
		return Acquisition{}, err
	}
	o.Measurement, o.Place = intent.Measurement, intent.Place
	if why != "" {
		return o.finish(why)
	}
	for i := range plans {
		o.Reused += len(plans[i].saved)
	}
	if why := pending(plans, q.MaxPages); why != "" {
		return o.finish(why)
	}
	if len(plans) == 1 {
		if _, needed := plans[0].next(); needed == 0 {
			why, err := o.verifySingle(ctx, root, plans[0], inventory)
			if err != nil {
				return Acquisition{}, err
			}
			return o.finish(why)
		}
	}
	stage := ""
	if !q.DryRun {
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() {
			return Acquisition{}, fail("store_error", "expected a local store directory")
		}
		stage, err = os.MkdirTemp(root, ".acquire-")
		if err != nil {
			return Acquisition{}, fail("store_error", "cannot create private acquisition directory")
		}
		defer os.RemoveAll(stage)
	}
	ids, why, err := o.expand(ctx, root, stage, day, plans, download)
	if err != nil {
		return Acquisition{}, err
	}
	if why != "" || q.DryRun || len(ids) == 0 {
		return o.finish(why)
	}

	// Rehearse the full post-install inventory. This rechecks the combined
	// file, byte and row limits and prevents a subset from hiding a competitor.
	for _, p := range plans {
		if _, err := portals.CopyCapture(ctx, root, stage, p.source.CaptureID); err != nil {
			return Acquisition{}, err
		}
	}
	for _, w := range inventory {
		for _, id := range w.IDs {
			if _, err := portals.CopySample(ctx, root, stage, id); err != nil {
				return Acquisition{}, err
			}
		}
	}
	combined, err := findInventory(ctx, stage)
	if err != nil {
		return Acquisition{}, err
	}
	after, err := e.findSaved(ctx, stage, q.FindQuery, entries, combined)
	if err != nil {
		return Acquisition{}, err
	}
	if len(plans) == 1 {
		if after.Selection != nil || !slices.Contains(after.Reasons, "insufficient_saved_candidates") {
			return o.finish("unexpected_candidates")
		}
		why, err = o.verifySingle(ctx, stage, plans[0], combined)
	} else {
		why, err = supportedOrder(ctx, stage, plans, after)
	}
	if err != nil {
		return Acquisition{}, err
	}
	if why != "" {
		return o.finish(why)
	}
	// Check the response budget too, before exposing new content.
	o.Result, o.Installed = after, len(ids)
	if _, err := o.finish(""); err != nil {
		return Acquisition{}, err
	}
	// Verify the installed pages, parent catalog and publisher directories
	// with the ordinary offline entry point while rollback is still possible.
	verify := func() error {
		request := q.FindQuery
		checked, installed, err := e.loadFind(ctx, root, &request)
		if err != nil {
			return err
		}
		if o.Standalone != nil {
			proof := o
			proof.Standalone = nil
			why, err := proof.verifySingle(ctx, root, plans[0], installed)
			if err != nil {
				return err
			}
			if why != "" || !reflect.DeepEqual(proof.Standalone, o.Standalone) {
				return fail("store_changed", "standalone pages changed during acquisition")
			}
		}
		actual, err := e.findSaved(ctx, root, request, checked, installed)
		if err != nil {
			return err
		}
		if actual.Digest != after.Digest {
			return fail("store_changed", "inventory changed during acquisition, rerun find_source")
		}
		o.Result = actual
		return nil
	}
	if err := portals.PublishSamples(ctx, root, stage, ids, verify); err != nil {
		return Acquisition{}, err
	}
	return o.finish("")
}

// A disagreement about values or usable coverage is useful evidence. Keep
// that evidence for review, but do not admit a structurally invalid series.
func structuralFailure(reasons []string) string {
	for _, r := range reasons {
		switch r {
		case "missing_access_day", "different_access_days", "partial_query", "ambiguous_keys", "invalid_period_keys", "different_scope", "future_observations", "unverified_publisher", "unverified_resource_link", "invalid_publisher_clock", "incompatible_units", "conflicting_methods", "no_common_upstream", "circular_reference":
			return r
		}
	}
	return ""
}
