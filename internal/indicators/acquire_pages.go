package indicators

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

const maxCandidatePages = 8

// Only resume exactly reviewed projections. In particular, do not extend a
// saved query carrying arbitrary extra filters or a partial time range.
func (p *acquisitionPlan) resume(v sampleView, measure, day string) string {
	if p.saved != nil {
		return "multiple_saved_windows"
	}
	w := v.window
	if w.Ambiguous || len(w.Pages) > maxCandidatePages {
		return "ambiguous_saved_pages"
	}
	q := w.Pages[0].Request
	if q.Limit < 1 || q.Limit > 500 || !slices.Equal(q.Columns, p.page.Columns) {
		return "different_saved_projection"
	}
	if !maps.Equal(q.Filters, p.page.Filters) {
		// A verified, previously queried five-digit regional code is also safe
		// if every returned row has that exact code and the requested name.
		key := codeColumn(measure)
		code := q.Filters[p.field(key)]
		if p.source.Portal != "generalitat" || key == "" || len(q.Filters) != 1 || len(code) != 5 || strings.Trim(code, "0123456789") != "" || p.page.Filters[p.field(key)] != "" {
			return "different_saved_filter"
		}
	}
	p.page.Limit, p.page.Filters = q.Limit, q.Filters
	p.saved = map[int]portals.Result{}
	for _, page := range w.Pages {
		if why := p.accept(page, measure, v.place, day); why != "" {
			return why
		}
	}
	return ""
}

func (p *acquisitionPlan) accept(r portals.Result, measure, place, day string) string {
	q := r.Request
	if q.Limit != p.page.Limit || q.Offset < 0 || q.Offset%q.Limit != 0 || q.Offset/q.Limit >= maxCandidatePages ||
		!slices.Equal(q.Columns, p.page.Columns) || !maps.Equal(q.Filters, p.page.Filters) ||
		len(r.Rows) > q.Limit || r.More && len(r.Rows) != q.Limit || validateValuePage(p.base, r, p.page.Columns, nil) != nil {
		return "invalid_page"
	}
	if p.base.Mode == "ckan_datastore" && (r.Total == nil || len(r.Datasets) != 1 || !slices.Equal(p.base.Datasets[0].Fields, r.Datasets[0].Fields)) {
		return "unverified_datastore_schema_or_total"
	}
	if day != "" && r.Sources[1].AccessDate != day {
		return "different_access_days"
	}
	w := sampleWindow{Pages: []portals.Result{r}}
	scope, city := seriesPlace(p.source, w)
	if city == "" || city != place {
		return "municipality_not_verified"
	}
	v := sampleView{source: p.source, window: w, scope: scope, place: city}
	if _, reason := v.plan(measure); reason != "" {
		return reason
	}
	for offset, other := range p.saved {
		if offset == q.Offset || offset < q.Offset && !other.More || offset > q.Offset && !r.More ||
			!reflect.DeepEqual(r.Total, other.Total) {
			return "inconsistent_pages"
		}
	}
	if p.saved == nil {
		p.saved = map[int]portals.Result{}
	}
	p.saved[q.Offset] = r
	return ""
}

// Offset zero is mandatory. A later saved page proves that all intervening
// offsets are needed. A publisher's More bit can reveal additional work.
func (p *acquisitionPlan) next() (portals.ExpansionPage, int) {
	page := p.page
	required := 1
	for offset, r := range p.saved {
		n := offset/page.Limit + 1
		if r.More {
			n++
		}
		required = max(required, n)
	}
	for i := 0; i < required; i++ {
		page.Offset = i * page.Limit
		if _, ok := p.saved[page.Offset]; !ok {
			break
		}
	}
	return page, required - len(p.saved)
}

func pending(plans []acquisitionPlan, budget int) string {
	total := 0
	for i := range plans {
		_, missing := plans[i].next()
		if len(plans[i].saved)+missing > maxCandidatePages {
			return "candidate_page_limit"
		}
		total += missing
	}
	if total > budget {
		return "page_budget_exceeded"
	}
	return ""
}

type stagePage func(context.Context, string, string, string, portals.ExpansionPage) (portals.ExpansionReceipt, error)

func (o *Acquisition) expand(ctx context.Context, root, stage, day string, plans []acquisitionPlan, download stagePage) ([]string, string, error) {
	var ids []string
	var bytes int
	for i := range plans {
		p := &plans[i]
		for {
			if why := pending(plans, o.Request.MaxPages-o.Fetched); why != "" {
				return nil, why, nil
			}
			page, missing := p.next()
			if missing == 0 {
				break
			}
			preview, err := new(portals.Engine).ExpandOne(ctx, root, p.source.CaptureID, page, false)
			if err != nil {
				return nil, "", err
			}
			entry := AcquiredPage{SourceID: p.source.ID, ExpansionReceipt: preview}
			o.Pages = append(o.Pages, entry)
			if o.Request.DryRun {
				break
			}
			receipt, err := download(ctx, root, stage, p.source.CaptureID, page)
			if err != nil {
				if ctx.Err() != nil {
					return nil, "", ctx.Err()
				}
				var problem *snapshot.Error
				if errors.As(err, &problem) {
					o.FailureCode = problem.Code
				}
				return nil, "acquisition_failed", nil
			}
			o.Fetched++
			if receipt.URL != preview.URL || receipt.Receipt == nil || receipt.Receipt.URL != preview.URL || receipt.DryRun {
				return nil, "unexpected_receipt", nil
			}
			o.Pages[len(o.Pages)-1].ExpansionReceipt = receipt
			bytes += receipt.Receipt.Bytes
			if bytes > 16<<20 {
				return nil, "byte_budget_exceeded", nil
			}
			if receipt.SampleID == "" || receipt.Rows == 0 {
				return nil, "empty_page", nil
			}
			r, err := portals.ReadSample(ctx, stage, receipt.SampleID)
			if err != nil {
				return nil, "", err
			}
			if !reflect.DeepEqual(preview.Request, r.Request) || len(r.Sources) != 2 || !reflect.DeepEqual(r.Sources[1], *receipt.Receipt) {
				return nil, "unexpected_receipt", nil
			}
			if why := p.accept(r, o.Measurement, o.Place, day); why != "" {
				return nil, why, nil
			}
			ids = append(ids, receipt.SampleID)
		}
	}
	return ids, "", nil
}
