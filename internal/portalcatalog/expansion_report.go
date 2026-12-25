package portalcatalog

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

const expansionFolder = "catalog-expansions"
const expansionVersion = "catalog-expansion/v1"
const expansionLimit = 16 << 20

type ExpansionSummary struct {
	Version         string                      `json:"version"`
	ExpansionID     string                      `json:"expansion_id,omitempty"`
	Request         ExpansionRequest            `json:"request"`
	CatalogID       string                      `json:"catalog_id"`
	Radius          float64                     `json:"pair_radius_m"`
	Sources         int                         `json:"sources"`
	InitialRows     int                         `json:"initial_rows"`
	Rows            int                         `json:"rows"`
	ExpandedSources int                         `json:"expanded_sources"`
	CompleteSources int                         `json:"complete_sources"`
	Requests        int                         `json:"requests"`
	SuccessfulBytes int64                       `json:"successful_response_bytes"`
	Kinds           map[string]int              `json:"source_kinds"`
	Stops           map[string]int              `json:"stops"`
	Checks          int                         `json:"checks"`
	Modes           map[string]*ExpansionCounts `json:"modes"`
	Note            string                      `json:"note"`
}

type ExpansionCounts struct {
	Checks          int            `json:"checks"`
	InitialComplete int            `json:"initial_complete_matches"`
	Matched         int            `json:"matched"`
	Complete        int            `json:"complete_matches"`
	Status          map[string]int `json:"status"`
	Decisions       map[string]int `json:"decisions"`
	Independence    map[string]int `json:"independence"`
	SharedMetadata  int            `json:"shared_metadata"`
	SharedData      int            `json:"shared_data"`
}

type ExpansionCheck struct {
	Left           string             `json:"left_capture_id"`
	Right          string             `json:"right_capture_id"`
	Mode           string             `json:"mode"`
	InitialPairs   int                `json:"initial_pairs"`
	InitialPartial bool               `json:"initial_partial"`
	Status         string             `json:"status"`
	Pairs          *int               `json:"total_pairs,omitempty"`
	Partial        *bool              `json:"partial,omitempty"`
	Cardinality    string             `json:"cardinality,omitempty"`
	Decision       string             `json:"decision"`
	Reasons        []string           `json:"reasons"`
	Independence   string             `json:"independence"`
	QualitySHA     string             `json:"quality_sha256"`
	Assessment     portaljoin.Request `json:"assessment" jsonschema:"Arguments for assess_join_quality in the expansion store."`
}

type expansionReport struct {
	Summary ExpansionSummary  `json:"summary"`
	Sources []ExpansionSource `json:"sources"`
	Checks  []ExpansionCheck  `json:"checks"`
}

// Reconstruct the accepted source without trusting the acquisition journal.
// A saved HTTP failure is an operator observation, never replayed as data.
func verifyExpansionSource(ctx context.Context, root string, s ExpansionSource, ref MatrixSource, modes []string, pageSize int) error {
	bad := fail("digest_mismatch", "inconsistent expansion source")
	if s.Capture != ref.Capture || s.Portal != ref.Portal || s.Dataset != ref.Dataset || s.InitialRows != ref.Rows {
		return bad
	}
	p, err := portals.Replay(ctx, root, portals.Lookup{ID: s.Capture})
	if err != nil {
		return err
	}
	if len(p.Rows) != s.InitialRows || p.Portal != s.Portal {
		return bad
	}
	expanded := p
	pages := 1
	switch s.Kind {
	case "original":
		if s.SampleID != "" || s.PrefixID != "" || p.More && s.Stop == "" {
			return bad
		}
	case "filtered_cube":
		if s.SampleID != "" || s.PrefixID != "" || !p.More {
			return bad
		}
		expanded, err = portals.ReplayIdescatCube(ctx, root, portals.Lookup{ID: s.Capture})
		if err != nil {
			return err
		}
	case "prefix", "sequence":
		fields, err := projection(p, modes)
		if err != nil {
			return err
		}
		if !p.More || !slices.Equal(fields, s.Projection) {
			return bad
		}
		prefix, err := portals.ReadSample(ctx, root, s.PrefixID)
		if err != nil {
			return err
		}
		if prefix.Request.Limit > pageSize || !reflect.DeepEqual(prefix.Sources[0], p.Sources[0]) || !slices.Equal(prefix.Request.Columns, fields) || !samePrefix(p, prefix, fields) {
			return bad
		}
		expanded = prefix
		if s.Kind == "sequence" {
			h, err := portals.ReadHistory(ctx, root, s.SampleID)
			if err != nil {
				return err
			}
			if h.Manifest.BaseSampleID != s.PrefixID || h.PrimaryRows != h.Sampled || h.Resources != 1 || !samePrefix(prefix, h.Combined, fields) {
				return bad
			}
			pages = 0
			offset := 0
			for _, page := range h.Manifest.Pages {
				if page.Query.Order == "count" {
					continue
				}
				if page.Query.Limit > pageSize || page.Query.Order != "source" || page.Query.Offset != offset || page.Query.ResourceID != "" || page.Query.PublisherPoint {
					return bad
				}
				pages++
				offset += page.Rows
			}
			expanded = h.Combined
		} else if s.SampleID != s.PrefixID {
			return bad
		}
	default:
		return bad
	}
	if len(expanded.Rows) != s.Rows || (!expanded.More && expanded.Request.Offset == 0) != s.Complete || !reflect.DeepEqual(expanded.Total, s.Total) || pages != s.Pages {
		return bad
	}
	return nil
}

func (r *expansionReport) add(h MatrixHit, q portaljoin.Request, x Quality) {
	c := x.Compatibility
	item := ExpansionCheck{Left: h.Left.Capture, Right: h.Right.Capture, Mode: h.Mode, InitialPairs: *h.TotalPairs, InitialPartial: *h.Partial, Status: c.Status, Pairs: c.TotalPairs, Partial: c.Partial, Cardinality: c.Cardinality, Decision: x.Decision, Reasons: x.Reasons, Independence: x.Relationship.Independence, Assessment: q, QualitySHA: x.ResultSHA256}
	r.Checks = append(r.Checks, item)
	a := r.Summary.Modes[h.Mode]
	if a == nil {
		a = &ExpansionCounts{Status: map[string]int{}, Decisions: map[string]int{}, Independence: map[string]int{}}
		r.Summary.Modes[h.Mode] = a
	}
	a.Checks++
	if !item.InitialPartial {
		a.InitialComplete++
	}
	if item.Status == "matched" {
		a.Matched++
		if item.Partial != nil && !*item.Partial {
			a.Complete++
		}
	}
	a.Status[item.Status]++
	a.Decisions[item.Decision]++
	a.Independence[item.Independence]++
	if len(x.Relationship.SharedMetadataDigests) > 0 {
		a.SharedMetadata++
	}
	if len(x.Relationship.SharedDataDigests) > 0 {
		a.SharedData++
	}
}

func buildExpansion(ctx context.Context, root, matrix string, in ExpansionInputs) (expansionReport, error) {
	var r expansionReport
	plan, err := planExpansion(ctx, matrix, in.Request)
	if err != nil {
		return r, err
	}
	if len(in.Sources) != len(plan.sources) {
		return r, fail("digest_mismatch", "expansion cohort differs from matrix")
	}
	r.Summary = ExpansionSummary{Version: expansionVersion, Request: in.Request, CatalogID: plan.matrix.Request.CatalogID, Radius: plan.matrix.Request.Radius, Sources: len(in.Sources), Kinds: map[string]int{}, Stops: map[string]int{}, Checks: len(plan.hits), Modes: map[string]*ExpansionCounts{}, Note: "Rechecked previously matched dual-axis suggestions only. Distinct sources count original captures. Complete refers to a query, including any filters. A match does not establish independence, historical coverage or fitness for a study."}
	r.Sources = in.Sources
	inputs := map[string]portaljoin.Input{}
	for i, s := range in.Sources {
		if err := verifyExpansionSource(ctx, root, s, plan.sources[i], plan.needs[s.Capture], in.Request.PageSize); err != nil {
			return r, fmt.Errorf("expansion input %d: %w", i, err)
		}
		inputs[s.Capture] = s.input()
		a := &r.Summary
		a.Kinds[s.Kind]++
		if s.Stop != "" {
			a.Stops[s.Stop]++
		}
		a.InitialRows += s.InitialRows
		a.Rows += s.Rows
		if s.Complete {
			a.CompleteSources++
		}
		if s.Rows > s.InitialRows {
			a.ExpandedSources++
		}
		a.Requests += len(s.Calls)
		for _, call := range s.Calls {
			if call.Status == "ok" {
				a.SuccessfulBytes += int64(call.Bytes)
			}
		}
		if s.Pages > in.Request.MaxPages || a.Requests > in.Request.MaxRequests {
			return r, fail("digest_mismatch", "expansion exceeds recorded bounds")
		}
	}
	for i, h := range plan.hits {
		q := *h.Join
		q.Left, q.Right = inputs[h.Left.Capture], inputs[h.Right.Capture]
		x, err := AssessQuality(ctx, root, q)
		if err != nil {
			return r, fmt.Errorf("expansion check %d %s %s/%s: %w", i, h.Mode, h.Left.Dataset, h.Right.Dataset, err)
		}
		r.add(h, q, x)
	}
	return r, ctx.Err()
}

func storeExpansion(root string, r expansionReport) (ExpansionSummary, error) {
	data, err := json.Marshal(r)
	if err != nil || len(data) > expansionLimit {
		return ExpansionSummary{}, fail("budget_exceeded", "expansion report exceeds 16 MiB")
	}
	id := snapshot.Hash(data)
	dir := filepath.Join(root, expansionFolder)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return ExpansionSummary{}, err
	}
	if f, err := os.Lstat(dir); err != nil || !f.IsDir() {
		return ExpansionSummary{}, fail("store_error", "invalid expansion directory")
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return ExpansionSummary{}, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Chmod(f.Name(), 0400) != nil {
		return ExpansionSummary{}, fail("store_error", "cannot save expansion")
	}
	if err = os.Link(f.Name(), filepath.Join(dir, id+".json")); err != nil && !os.IsExist(err) {
		return ExpansionSummary{}, err
	}
	out, err := loadExpansion(root, id)
	return out.Summary, err
}

func loadExpansion(root, id string) (expansionReport, error) {
	var r expansionReport
	if !snapshot.DigestPattern.MatchString(id) {
		return r, fail("invalid_request", "expected an expansion_id")
	}
	dir := filepath.Join(root, expansionFolder)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return r, fail("expansion_unavailable", "expansion unavailable")
	}
	if err := decodeMatrixFile(dir, id+".json", id, expansionLimit, &r); err != nil {
		return r, err
	}
	if r.Summary.Version != expansionVersion || r.Summary.ExpansionID != "" || len(r.Sources) != r.Summary.Sources || len(r.Checks) != r.Summary.Checks || len(r.Checks) > maxExpansionPairs || len(r.Sources) > maxExpansionSources {
		return r, fail("digest_mismatch", "invalid expansion receipt")
	}
	r.Summary.ExpansionID = id
	return r, nil
}

func ExpandCatalog(ctx context.Context, src, matrix, root, samples string, q ExpansionRequest, online bool) (ExpansionSummary, error) {
	in, err := AcquireExpansion(ctx, src, matrix, root, samples, q, online)
	if err != nil {
		return ExpansionSummary{}, err
	}
	r, err := buildExpansion(ctx, root, matrix, in)
	if err != nil {
		return ExpansionSummary{}, err
	}
	return storeExpansion(root, r)
}

// ReplayExpansion reopens the original matrix and verifies every input
// and quality assessment. No HTTP, cached evaluator or new writes are used.
func ReplayExpansion(ctx context.Context, root, matrix, id string) (ExpansionSummary, error) {
	old, err := loadExpansion(root, id)
	if err != nil {
		return ExpansionSummary{}, err
	}
	r, err := buildExpansion(ctx, root, matrix, ExpansionInputs{Request: old.Summary.Request, Sources: old.Sources})
	if err != nil {
		return ExpansionSummary{}, err
	}
	b, err := json.Marshal(r)
	if err != nil || snapshot.Hash(b) != id {
		return ExpansionSummary{}, fail("verification_failed", "expansion no longer matches the original receipt")
	}
	return old.Summary, nil
}
