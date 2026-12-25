package portalcatalog

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

const maxExpansionPairs = 2000
const maxExpansionSources = 256

type ExpansionRequest struct {
	PreviousID  string `json:"previous_id,omitempty"`
	MatrixID    string `json:"matrix_id"`
	Mode        string `json:"mode,omitempty"`
	PageSize    int    `json:"page_size"`
	MaxPages    int    `json:"max_pages"`
	MaxRequests int    `json:"max_requests"`
}

type ExpansionCall struct {
	URL       string `json:"url"`
	CheckedAt string `json:"checked_at"`
	Status    string `json:"status"`
	SHA256    string `json:"sha256,omitempty"`
	Bytes     int    `json:"bytes,omitempty"`
}

type ExpansionSource struct {
	Capture     string          `json:"capture_id"`
	Portal      string          `json:"portal"`
	Dataset     string          `json:"dataset_id"`
	Kind        string          `json:"kind"`
	InitialRows int             `json:"initial_rows"`
	Rows        int             `json:"rows"`
	Complete    bool            `json:"complete_query"`
	Total       *int            `json:"publisher_total,omitempty"`
	Projection  []string        `json:"projection,omitempty"`
	SampleID    string          `json:"sample_id,omitempty"`
	PrefixID    string          `json:"prefix_id,omitempty"`
	Pages       int             `json:"pages"`
	Stop        string          `json:"stop,omitempty"`
	Calls       []ExpansionCall `json:"calls,omitempty"`
}

func (s ExpansionSource) input() portaljoin.Input {
	if s.SampleID != "" {
		return portaljoin.Input{SampleID: s.SampleID}
	}
	return portaljoin.Input{CaptureIDs: []string{s.Capture}, FullCube: s.Kind == "filtered_cube"}
}

type ExpansionInputs struct {
	Request ExpansionRequest  `json:"request"`
	Sources []ExpansionSource `json:"sources"`
}

type expansionPlan struct {
	matrix  MatrixSummary
	hits    []MatrixHit
	needs   map[string][]string
	sources []MatrixSource
}

func planExpansion(ctx context.Context, store string, q ExpansionRequest) (expansionPlan, error) {
	plan := expansionPlan{needs: make(map[string][]string)}
	if !snapshot.DigestPattern.MatchString(q.MatrixID) || q.Mode != "" && q.Mode != "space_time" && q.Mode != "municipality_time" || q.PageSize < 5 || q.PageSize > 500 || q.MaxPages < 2 || q.MaxPages > 16 || q.MaxRequests < 0 || q.MaxRequests > 128 {
		return plan, fail("invalid_request", "expected a matrix, optional joint mode, page_size 5..500, max_pages 2..16, max_requests 0..128")
	}
	for _, mode := range []string{"space_time", "municipality_time"} {
		if q.Mode != "" && mode != q.Mode {
			continue
		}
		page := MatrixPage{Query: MatrixQuery{MatrixID: q.MatrixID, Mode: mode, Status: "matched", Limit: maxExpansionPairs}}
		if err := page.read(ctx, store); err != nil {
			return plan, err
		}
		if len(plan.hits)+page.Total > maxExpansionPairs {
			return plan, fail("budget_exceeded", "at most 2000 matched dual-axis checks")
		}
		plan.matrix = page.Summary
		for _, h := range page.Checks {
			for _, s := range []MatrixSource{h.Left, h.Right} {
				if _, ok := plan.needs[s.Capture]; !ok {
					plan.sources = append(plan.sources, s)
				}
				if !slices.Contains(plan.needs[s.Capture], mode) {
					plan.needs[s.Capture] = append(plan.needs[s.Capture], mode)
				}
			}
			plan.hits = append(plan.hits, h)
		}
	}
	if len(plan.sources) > maxExpansionSources {
		return plan, fail("budget_exceeded", "at most 256 distinct captures per expansion")
	}
	return plan, nil
}

func prefixIndex(folder string) (map[string]string, error) {
	m := map[string]string{}
	if folder == "" {
		return m, nil
	}
	f, err := os.Open(filepath.Join(folder, "journal.ndjson"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return nil, fail("invalid_request", "expected a bounded expansion journal")
	}
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		var v struct {
			Capture string `json:"capture_id"`
			Sample  string `json:"sample_id"`
		}
		if json.Unmarshal(s.Bytes(), &v) != nil || !snapshot.DigestPattern.MatchString(v.Capture) || !snapshot.DigestPattern.MatchString(v.Sample) || m[v.Capture] != "" {
			return nil, fail("invalid_request", "expected unique verified sample references")
		}
		m[v.Capture] = v.Sample
	}
	return m, s.Err()
}

func projection(page portals.Result, modes []string) ([]string, error) {
	f, err := Profile(page)
	if err != nil {
		return nil, err
	}
	var cols []string
	for _, v := range []struct {
		axis portaljoin.Axis
		use  bool
	}{{f.Space, slices.Contains(modes, "space_time")}, {f.Municipality, slices.Contains(modes, "municipality_time")}, {f.Time, true}} {
		if !v.use {
			continue
		}
		if automaticKind(v.axis) == "" {
			return nil, fail("digest_mismatch", "missing automatic axis in matrix capture")
		}
		for _, col := range v.axis.Selected.Fields {
			if !slices.Contains(cols, col) {
				cols = append(cols, col)
			}
		}
	}
	return cols, nil
}

// Re-reading a larger prefix must preserve the baseline keys, row order and
// published count when known. A partial response is never padded with zeros.
func samePrefix(a, b portals.Result, columns []string) bool {
	// A filtered page can have an identical leading projection and still
	// represent a smaller population than the original catalogue query.
	if len(a.Request.Filters) != 0 || len(b.Request.Filters) != 0 {
		return false
	}
	if a.Portal != b.Portal || a.Request.DatasetID != b.Request.DatasetID || a.Request.ResourceID != b.Request.ResourceID || a.Request.Offset != 0 || b.Request.Offset != 0 || len(a.Rows) > len(b.Rows) || len(columns) == 0 || a.Total != nil && !reflect.DeepEqual(a.Total, b.Total) {
		return false
	}
	// Socrata requests one extra row. A formerly nonterminal prefix
	// cannot become terminal at the same length without a revision.
	if a.Mode == "socrata" && a.More && !b.More && len(a.Rows) == len(b.Rows) {
		return false
	}
	for i, row := range a.Rows {
		for _, c := range columns {
			if !reflect.DeepEqual(row[c], b.Rows[i][c]) {
				return false
			}
		}
	}
	return true
}

type expansionEngine interface {
	CapturePrefix(context.Context, string, portals.Seed, portals.Request) (portals.Result, string, string, error)
	CaptureHistory(context.Context, string, portals.Result, portals.HistoryQuery) (portals.HistoryPage, error)
}

type expander struct {
	root     string
	samples  string
	prefixes map[string]string
	request  ExpansionRequest
	engine   expansionEngine
	left     int
	last     time.Time
}

func (e *expander) allow(ctx context.Context, s *ExpansionSource) bool {
	if e.engine == nil {
		s.Stop = "offline"
		return false
	}
	if e.left == 0 {
		s.Stop = "request_budget"
		return false
	}
	if d := time.Until(e.last.Add(250 * time.Millisecond)); d > 0 {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
		}
	}
	e.left--
	e.last = time.Now().UTC()
	return true
}
func (e *expander) record(s *ExpansionSource, url string, p portals.Source, err error) error {
	call := ExpansionCall{URL: url, CheckedAt: e.last.Format(time.RFC3339), Status: "ok", SHA256: p.SHA256, Bytes: p.Bytes}
	if err != nil {
		var x *snapshot.Error
		if !errors.As(err, &x) || x.Code == "digest_mismatch" || x.Code == "store_error" {
			return err
		}
		call.Status = x.Code
		s.Stop = x.Code
	}
	s.Calls = append(s.Calls, call)
	return nil
}

func (e *expander) expand(ctx context.Context, src string, ref MatrixSource, modes []string) (ExpansionSource, error) {
	s := ExpansionSource{Capture: ref.Capture, Portal: ref.Portal, Dataset: ref.Dataset, InitialRows: ref.Rows, Kind: "original", Pages: 1}
	p, err := portals.CopyCapture(ctx, src, e.root, s.Capture)
	if err != nil {
		return s, err
	}
	if p.Portal != ref.Portal || len(p.Rows) != ref.Rows || len(p.Datasets) != 1 || p.Request.DatasetID != ref.Dataset && p.Datasets[0].ID != ref.Dataset && !(p.IdescatSelection != nil && p.IdescatSelection.Table == ref.Dataset) {
		return s, fail("digest_mismatch", "matrix identity differs from verified capture")
	}
	s.Rows, s.Total, s.Complete = len(p.Rows), p.Total, p.Request.Offset == 0 && !p.More
	if s.Complete {
		return s, nil
	}
	if p.Mode == "jsonstat_cells" && p.Portal == "idescat" {
		cube, err := portals.ReplayIdescatCube(ctx, e.root, portals.Lookup{ID: s.Capture})
		if err != nil {
			return s, err
		}
		s.Kind, s.Rows, s.Complete = "filtered_cube", len(cube.Rows), true
		return s, nil
	}
	if p.Mode != "socrata" && p.Mode != "ckan_datastore" || p.Request.Offset != 0 || p.Request.GroupBy != "" || len(p.Request.Filters) != 0 {
		s.Stop = "unsupported_expansion"
		return s, nil
	}
	cols, err := projection(p, modes)
	if err != nil {
		return s, err
	}
	s.Projection = cols
	var prefix portals.Result
	id := e.prefixes[ref.Capture]
	if id != "" {
		candidate, err := portals.ReadSample(ctx, e.samples, id)
		if err != nil {
			return s, err
		}
		if candidate.Mode != p.Mode || !reflect.DeepEqual(candidate.Sources[0], p.Sources[0]) || candidate.Request.ResourceID != p.Request.ResourceID || candidate.Request.DatasetID != p.Request.DatasetID {
			return s, fail("digest_mismatch", "sample does not match the catalog resource")
		}
		if candidate.Request.Limit <= e.request.PageSize && slices.Equal(candidate.Request.Columns, cols) {
			prefix = candidate
		} else {
			id = ""
		}
	}
	if id == "" {
		if !e.allow(ctx, &s) {
			return s, ctx.Err()
		}
		seed, err := portals.ExpansionSeed(ctx, e.root, ref.Capture)
		if err != nil {
			return s, err
		}
		q := p.Request
		q.Limit, q.Columns = e.request.PageSize, cols
		for {
			var url string
			prefix, id, url, err = e.engine.CapturePrefix(ctx, e.root, seed, q)
			var source portals.Source
			if err == nil {
				source = prefix.Sources[1]
			}
			if fatal := e.record(&s, url, source, err); fatal != nil {
				return s, fatal
			}
			if err == nil {
				s.Stop = ""
				break
			}
			if s.Stop != "budget_exceeded" || q.Limit/2 < len(p.Rows) || !e.allow(ctx, &s) {
				return s, ctx.Err()
			}
			q.Limit /= 2
		}
	} else {
		if _, err := portals.CopySample(ctx, e.samples, e.root, id); err != nil {
			return s, err
		}
	}
	if !samePrefix(p, prefix, cols) {
		s.Stop = "prefix_changed"
		return s, nil
	}
	s.Kind, s.Rows, s.Total, s.Complete, s.PrefixID, s.SampleID = "prefix", len(prefix.Rows), prefix.Total, !prefix.More, id, id
	if !prefix.More {
		return s, nil
	}
	err = e.extend(ctx, &s, prefix, nil)
	return s, err
}

const expansionRowLimit = 3500

// An unchanged count alone cannot detect edits or data moving between
// pages. Verify the last accepted page again before extending the cursor.
func (e *expander) boundary(ctx context.Context, s *ExpansionSource, base portals.Result, old portals.HistoryPage) (bool, error) {
	url, err := portals.HistoryURL(base, old.Query)
	if err != nil {
		return false, err
	}
	if !e.allow(ctx, s) {
		return false, ctx.Err()
	}
	now, err := e.engine.CaptureHistory(ctx, e.root, base, old.Query)
	if fatal := e.record(s, url, now.Source, err); fatal != nil {
		return false, fatal
	}
	if err != nil {
		return false, ctx.Err()
	}
	if old.Source.SHA256 != now.Source.SHA256 || old.Rows != now.Rows || !reflect.DeepEqual(old.Total, now.Total) {
		s.Stop = "boundary_changed"
		return false, nil
	}
	return true, nil
}

func (e *expander) extend(ctx context.Context, s *ExpansionSource, base portals.Result, prior *portals.History) error {
	pages := []portals.HistoryPage{}
	size := base.Request.Limit
	total := base.Total
	counted := false
	offset := 0
	n := 0
	if prior != nil {
		// Earlier source pages come from one verified, contiguous native
		// sequence. Recheck the total before appending more Socrata rows.
		total = prior.Combined.Total
		for _, p := range prior.Manifest.Pages {
			if p.Query.Order == "source" {
				pages = append(pages, p)
				offset += p.Rows
				size = p.Query.Limit
				n++
			}
		}
		if n < 2 {
			return fail("digest_mismatch", "missing source sequence")
		}
		if ok, err := e.boundary(ctx, s, base, pages[n-1]); !ok || err != nil {
			return err
		}
	}
	for n < e.request.MaxPages && offset < expansionRowLimit {
		q := portals.HistoryQuery{Order: "source", Limit: min(size, expansionRowLimit-offset), Offset: offset}
		if base.Mode == "socrata" && !counted {
			q = portals.HistoryQuery{Order: "count", Limit: 1}
		}
		url, err := portals.HistoryURL(base, q)
		if err != nil {
			s.Stop = "unsupported_paging"
			break
		}
		if !e.allow(ctx, s) {
			break
		}
		page, err := e.engine.CaptureHistory(ctx, e.root, base, q)
		if fatal := e.record(s, url, page.Source, err); fatal != nil {
			return fatal
		}
		if err != nil {
			if q.Order == "source" && s.Stop == "budget_exceeded" && q.Limit > 1 {
				size = q.Limit / 2
				continue
			}
			break
		}
		s.Stop = ""
		if page.Total != nil {
			if total != nil && *total != *page.Total {
				s.Stop = "publisher_total_changed"
				return nil
			}
			total = page.Total
		}
		if total == nil || *total <= len(base.Rows) {
			s.Stop = "unverified_total"
			return nil
		}
		pages = append(pages, page)
		if q.Order == "count" {
			counted = true
			continue
		}
		offset += page.Rows
		n++
		if offset >= *total {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if prior != nil && offset <= prior.PrimaryRows {
		return nil
	}
	if offset < len(base.Rows) || len(pages)-btoi(counted) < 2 {
		if s.Stop == "" {
			s.Stop = "page_budget"
		}
		return nil
	}
	h, err := portals.InstallHistory(ctx, e.root, s.PrefixID, pages)
	if err != nil {
		var x *snapshot.Error
		if errors.As(err, &x) && x.Code == "inconsistent_history" {
			s.Stop = x.Code
			return nil
		}
		return err
	}
	if h.Sampled != h.PrimaryRows || h.Resources != 1 || !samePrefix(base, h.Combined, s.Projection) {
		s.Stop = "unstable_pages"
		return nil
	}
	s.SampleID, s.Kind, s.Rows, s.Complete, s.Total, s.Pages = h.ID, "sequence", len(h.Combined.Rows), !h.Combined.More, h.Combined.Total, len(pages)-btoi(counted)
	if !s.Complete && s.Stop == "" {
		s.Stop = "page_budget"
		if s.Rows == expansionRowLimit {
			s.Stop = "row_budget"
		}
	}
	return nil
}

func btoi(x bool) int {
	if x {
		return 1
	}
	return 0
}

// AcquireExpansion performs at most one acquisition per distinct input.
// Roots are operator-controlled and never accepted by a read tool.
func AcquireExpansion(ctx context.Context, src, matrix, root, samples string, q ExpansionRequest, online bool) (ExpansionInputs, error) {
	var result ExpansionInputs
	if root == "" || src == "" || matrix == "" || filepath.Clean(root) == filepath.Clean(src) || filepath.Clean(root) == filepath.Clean(matrix) || (!online && q.MaxRequests != 0) {
		return result, fail("invalid_request", "provide separate stores and opt into network reads with -online")
	}
	plan, err := planExpansion(ctx, matrix, q)
	if err != nil {
		return result, err
	}
	prefixes, err := prefixIndex(samples)
	if err != nil {
		return result, err
	}
	e := expander{request: q, left: q.MaxRequests, root: root, prefixes: prefixes, samples: filepath.Join(samples, "store")}
	if online {
		e.engine = &portals.Engine{}
	}
	var old expansionReport
	if q.PreviousID != "" {
		old, err = loadExpansion(root, q.PreviousID)
		if err != nil {
			return result, err
		}
		x := old.Summary.Request
		if x.MatrixID != q.MatrixID || x.Mode != q.Mode || x.PageSize != q.PageSize || q.MaxPages < x.MaxPages || len(old.Sources) != len(plan.sources) {
			return result, fail("invalid_request", "resume the same matrix, mode and page size without shrinking the page budget")
		}
	}
	result.Request = q
	for i, ref := range plan.sources {
		var s ExpansionSource
		if q.PreviousID != "" {
			s = old.Sources[i]
			if err = verifyExpansionSource(ctx, root, s, ref, plan.needs[ref.Capture], q.PageSize); err != nil {
				return result, err
			}
			s.Calls = nil
		}
		switch {
		case q.PreviousID == "" || !s.Complete && s.Kind == "original":
			s, err = e.expand(ctx, src, ref, plan.needs[ref.Capture])
		case !s.Complete && s.Rows >= expansionRowLimit:
			s.Stop = "row_budget"
		case !s.Complete && (s.Kind == "prefix" || s.Kind == "sequence") && s.Pages < q.MaxPages:
			var prior *portals.History
			prefix, readErr := portals.ReadSample(ctx, root, s.PrefixID)
			if readErr != nil {
				return result, readErr
			}
			if s.Kind == "sequence" {
				prior, err = portals.ReadHistory(ctx, root, s.SampleID)
				if err != nil {
					return result, err
				}
				for _, p := range prior.Manifest.Pages {
					if p.Source.AccessDate != time.Now().UTC().Format(time.DateOnly) {
						prior = nil
						break
					}
				}
			}
			// An older sequence must be refreshed from offset zero. Keep
			// the prior receipt intact, even when a refresh is incomplete.
			if prior == nil && s.Kind == "sequence" {
				s.Stop = "refresh_required"
				s.Kind, s.SampleID, s.Rows, s.Pages, s.Total = "prefix", s.PrefixID, len(prefix.Rows), 1, prefix.Total
			}
			err = e.extend(ctx, &s, prefix, prior)
			if s.Rows < old.Sources[i].Rows {
				reason, calls := s.Stop, s.Calls
				s = old.Sources[i]
				s.Stop, s.Calls = reason, calls
			}
		}
		if err != nil {
			return result, err
		}
		result.Sources = append(result.Sources, s)
	}
	return result, nil
}
