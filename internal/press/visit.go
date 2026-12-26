package press

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// VisitStats describes the work of one search, before pagination.
type VisitStats struct {
	Captures int
	Pages    int
	IndexID  string
	Stale    bool
}

// ForEntities rejoins line-wrapped words for mention extraction only.
// Excerpts and byte offsets must always use the original page instead.
func ForEntities(text string) string {
	joined, _ := joinBreaks(text)
	return joined
}

// VisitMatches streams one hit per matching page and edition, before limit
// and offset. The callback receives the original page, winning expression and
// its position (0 for q.Query, 1..n for exact alternatives). Avoid retaining
// the full page or quoting normalized text as original evidence.
func VisitMatches(ctx context.Context, root string, q Request, alternatives []string, visit func(Hit, string, string, int) error) (VisitStats, error) {
	if err := ctx.Err(); err != nil {
		return VisitStats{}, err
	}
	if visit == nil || len(alternatives) > 24 || q.Query == "" && len(alternatives) > 0 {
		return VisitStats{}, invalid("expected a visitor and at most 24 alternatives for a query")
	}
	f, err := makeFilter(root, q)
	if err != nil {
		return VisitStats{}, err
	}
	aliases := make([]filter, 0, len(alternatives))
	for _, a := range alternatives {
		alt, err := makeFilter(root, Request{Query: a, Mode: "phrase", KeepBreaks: q.KeepBreaks})
		if err != nil {
			return VisitStats{}, err
		}
		alt.ExcerptOffset = f.ExcerptOffset
		aliases = append(aliases, alt)
	}
	sel, err := f.selectPages(ctx, root, aliases)
	if err != nil {
		return VisitStats{}, err
	}
	return f.visitMatches(ctx, root, sel, aliases, func(_ *Receipt, h Hit, text, expr string, index int) error {
		return visit(h, text, expr, index)
	})
}

// Tokenize once for all exact alternatives. A mixed exact and approximate
// primary match retains all its occurrences, including the OCR evidence.
func (f filter) bestMatch(r Receipt, p Page, i int, aliases []filter) (Hit, int, bool) {
	if len(aliases) == 0 {
		h, ok := f.evaluate(r, p, i)
		return h, 0, ok
	}
	tokens := tokenize(p.Text, !f.KeepBreaks)
	count, x, ok := f.matchExact(p.Text, tokens)
	if !ok {
		for j, a := range aliases {
			if hits, excerpts, match := a.matchExact(p.Text, tokens); match {
				h, keep := f.makeHit(r, p, i, hits, excerpts, true, 0)
				return h, j + 1, keep
			}
		}
	}
	approx := 0
	if f.OCR {
		count, x, ok, approx = f.matchOCRTokens(p.Text, tokens)
	}
	h, keep := f.makeHit(r, p, i, count, x, ok, approx)
	return h, 0, keep
}

func (f filter) visitMatches(ctx context.Context, root string, sel selection, aliases []filter, visit func(*Receipt, Hit, string, string, int) error) (VisitStats, error) {
	stats := VisitStats{Stale: sel.stale}
	remaining := maxScan
	if sel.info != nil {
		stats.IndexID = sel.info.ID
		remaining = indexInput
	}
	title := catalog.Normalize(f.Newspaper)
	err := walkFiles(ctx, root, sel.ids, remaining, func(r Receipt, pages []Page) error {
		keep := sel.pages[r.CaptureID]
		if sel.info != nil && len(keep) != len(pages) {
			return brokenIndex
		}
		stats.Captures++
		if sel.info == nil {
			stats.Pages += len(pages)
		}
		if title != "" && title != catalog.Normalize(r.Source.Newspaper) || f.Engine != "" && f.Engine != r.Engine || f.From > r.Source.IssueDate || f.Until != "" && f.Until < r.Source.IssueDate {
			return nil
		}
		for i, p := range pages {
			if keep != nil {
				if !keep[i] {
					continue
				}
				stats.Pages++
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if f.Page != 0 && p.Number != f.Page {
				continue
			}
			h, j, ok := f.bestMatch(r, p, i, aliases)
			if !ok {
				continue
			}
			expr := f.Query
			if j > 0 {
				expr = aliases[j-1].Query
			}
			if err := visit(&r, h, p.Text, expr, j); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return VisitStats{}, err
	}
	return stats, ctx.Err()
}
