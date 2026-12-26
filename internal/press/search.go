package press

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/history"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type Request struct {
	OCR           bool   `json:"ocr_tolerant,omitempty" jsonschema:"Allow one OCR edit in eligible query words. Verify approximate excerpts against the source."`
	Index         string `json:"index,omitempty" jsonschema:"auto (default), required for a current offline index, or scan to bypass it."`
	Query         string `json:"query,omitempty" jsonschema:"Search newspaper page text only. Omit for inventory or structured filters."`
	Mode          string `json:"mode,omitempty" jsonschema:"all (default) requires every word on one page. phrase requires consecutive words. any accepts any word."`
	Newspaper     string `json:"newspaper,omitempty" jsonschema:"Exact normalized title."`
	From          string `json:"from,omitempty" jsonschema:"First issue date (inclusive ISO day). Dates mentioned in the text are ignored."`
	Until         string `json:"until,omitempty" jsonschema:"Last issue date (inclusive ISO day)."`
	Street        string `json:"street,omitempty" jsonschema:"Full Barcelona name or codi_via. Search equivalent historical and registered spellings on the same page."`
	Capture       string `json:"capture_id,omitempty" jsonschema:"Pin one newspaper text edition."`
	Page          int    `json:"page,omitempty" jsonschema:"Exact page number from a search result."`
	Engine        string `json:"engine,omitempty"`
	KeepBreaks    bool   `json:"keep_breaks,omitempty" jsonschema:"Keep hyphenated line breaks as separate tokens instead of joining the split word."`
	Limit         int    `json:"limit,omitempty"`
	Offset        int    `json:"offset,omitempty"`
	ExcerptOffset int    `json:"excerpt_offset,omitempty" jsonschema:"Skip this many matching occurrences on a single page. Requires query, page and capture_id."`
}
type Excerpt struct {
	Approximate bool   `json:"approximate,omitempty"`
	Text        string `json:"text"`
	Match       string `json:"match"`
	Start       int    `json:"start_byte"`
	End         int    `json:"end_byte"`
	Line        int    `json:"line"`
}
type Hit struct {
	ApproximateHits int                     `json:"approximate_hits,omitempty"`
	NextExcerpt     *int                    `json:"next_excerpt_offset,omitempty"`
	Receipt         Receipt                 `json:"receipt"`
	Page            int                     `json:"page"`
	PDFPage         int                     `json:"pdf_page,omitempty"`
	PageSHA         string                  `json:"page_sha256"`
	Size            int                     `json:"text_bytes"`
	Hits            int                     `json:"text_hits"`
	Excerpts        []Excerpt               `json:"excerpts,omitempty"`
	Street          *history.StreetEvidence `json:"street,omitempty"`
}
type Results struct {
	Index    *IndexUse `json:"index,omitempty"`
	Stale    bool      `json:"stale_index,omitempty"`
	Distinct int       `json:"distinct_issue_pages"`
	Rows     []Hit     `json:"rows"`
	Total    int       `json:"total"`
	Next     *int      `json:"next_offset,omitempty"`
	Captures int       `json:"captures_checked"`
	Pages    int       `json:"pages_checked"`
	Note     string    `json:"note"`
}

func SearchTool() module.Tool {
	return contracts.Contextual("search_newspapers", "Search saved newspaper pages by words, phrase, issue date, title or historical street. Uses the local index when current. Enable ocr_tolerant to include approximate spellings. Returns short untrusted excerpts and page evidence. No downloads or local converters.", search, func(_ string, s *jsonschema.Schema) {
		p := s.Properties
		p["index"].Enum = []any{"auto", "required", "scan"}
		p["mode"].Enum = []any{"all", "phrase", "any"}
		p["engine"].Enum = []any{"text", "alto", "pdftext", "tesseract", "vision"}
		for _, k := range []string{"from", "until"} {
			p[k].Pattern = "^[0-9]{4}-[0-9]{2}-[0-9]{2}$"
		}
		zero, one, maxPage := 0., 1., 1000000.
		p["offset"].Minimum = &zero
		p["excerpt_offset"].Minimum = &zero
		p["page"].Minimum, p["page"].Maximum = &one, &maxPage
		n := 240
		p["newspaper"].MaxLength = &n
	})
}

var wordRE = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}\p{M}]*`)
var breakRE = regexp.MustCompile("^(?:\u00ad|[-‐‑\u00ad][ \t]*\r?\n[ \t]*)$")

type word struct {
	term   string
	lo, hi int
}

func tokenize(text string, join bool) []word {
	var out []word
	for _, pos := range wordRE.FindAllStringIndex(text, -1) {
		lo, hi := pos[0], pos[1]
		term := catalog.Normalize(text[lo:hi])
		if term == "" {
			continue
		}
		if join && len(out) > 0 {
			last := &out[len(out)-1]
			if len(last.term)+len(term) <= 256 && breakRE.MatchString(text[last.hi:lo]) {
				last.term += term
				last.hi = hi
				continue
			}
		}
		out = append(out, word{term, lo, hi})
	}
	return out
}
func excerpt(text string, start, end int) Excerpt {
	left, right := start, end
	for i := 0; i < 75 && left > 0; i++ {
		_, n := utf8.DecodeLastRuneInString(text[:left])
		left -= n
	}
	for i := 0; i < 75 && right < len(text); i++ {
		_, n := utf8.DecodeRuneInString(text[right:])
		right += n
	}
	return Excerpt{Text: text[left:right], Match: text[start:end], Start: start, End: end, Line: strings.Count(text[:start], "\n") + 1}
}

type filter struct {
	Request
	words []word
	want  map[string]bool
	roads *history.StreetMatcher
}

func makeFilter(root string, q Request) (filter, error) {
	if !slices.Contains([]string{"", "auto", "scan", "required"}, q.Index) || q.OCR && q.Query == "" || len(q.Query) > 2048 {
		return filter{}, invalid("invalid index mode or query, OCR requires a query up to 2048 bytes")
	}
	if q.Limit == 0 {
		q.Limit = 5
	}
	if q.Mode == "" {
		q.Mode = "all"
	}
	terms := tokenize(q.Query, !q.KeepBreaks)
	if q.ExcerptOffset < 0 || q.ExcerptOffset > 0 && (q.Capture == "" || q.Page == 0 || q.Query == "") {
		return filter{}, invalid("excerpt_offset requires a query and a pinned page")
	}
	if q.Offset < 0 || q.Limit < 1 || q.Limit > 20 || q.Page < 0 || q.Page > 1000000 || !slices.Contains([]string{"phrase", "all", "any"}, q.Mode) || !slices.Contains([]string{"", "text", "alto", "pdftext", "tesseract", "vision"}, q.Engine) || q.Query != "" && len(terms) == 0 || len(terms) > 24 || q.Query == "" && q.Mode != "all" {
		return filter{}, invalid("invalid newspaper search, expected at most 24 words")
	}
	if q.From != "" && !day(q.From) || q.Until != "" && (!day(q.Until) || q.Until < q.From) {
		return filter{}, invalid("expected ordered ISO issue days")
	}
	if q.Newspaper != "" && catalog.Normalize(q.Newspaper) == "" || q.Street != "" && catalog.Normalize(q.Street) == "" {
		return filter{}, invalid("expected a title or a street name")
	}
	f := filter{Request: q, words: terms, want: map[string]bool{}}
	for _, t := range terms {
		f.want[t.term] = true
	}
	if q.Street != "" {
		var err error
		f.roads, err = history.NewStreetMatcher(root, q.Street)
		if err != nil {
			return filter{}, err
		}
	}
	return f, nil
}

// Match on normalized tokens. Excerpts always retain the original UTF-8 bytes,
// including a line break that was joined for matching.
func (f filter) match(text string) (int, []Excerpt, bool, int) {
	if f.OCR {
		return f.matchOCR(text)
	}
	if len(f.words) == 0 {
		return 0, nil, true, 0
	}
	count, x, ok := f.matchExact(text, tokenize(text, !f.KeepBreaks))
	return count, x, ok, 0
}

func (f filter) matchExact(text string, tokens []word) (int, []Excerpt, bool) {
	found := map[string]bool{}
	hits := 0
	var excerpts []Excerpt
	for i, w := range tokens {
		if !f.want[w.term] {
			continue
		}
		end := w.hi
		if f.Mode == "phrase" {
			if len(tokens)-i < len(f.words) {
				break
			}
			ok := true
			for j, q := range f.words {
				if tokens[i+j].term != q.term {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			end = tokens[i+len(f.words)-1].hi
		}
		// Do not turn two distant words separated by a page of punctuation
		// into a single phrase or return an unbounded quotation.
		if end-w.lo > 1024 {
			continue
		}
		hits++
		if hits > f.ExcerptOffset && len(excerpts) < 3 {
			excerpts = append(excerpts, excerpt(text, w.lo, end))
		}
		found[w.term] = true
	}
	return hits, excerpts, hits > 0 && (f.Mode != "all" || len(found) == len(f.want))
}

type gap struct{ pos, size int }

func joinBreaks(text string) (string, []gap) {
	if !strings.ContainsAny(text, "-‐‑\u00ad") {
		return text, nil
	}
	var b strings.Builder
	var gaps []gap
	end := 0
	words := wordRE.FindAllStringIndex(text, -1)
	for i, w := range words {
		if i == 0 {
			continue
		}
		prev := words[i-1][1]
		if breakRE.MatchString(text[prev:w[0]]) {
			b.WriteString(text[end:prev])
			gaps = append(gaps, gap{b.Len(), w[0] - prev})
			end = w[0]
		}
	}
	if end == 0 {
		return text, nil
	}
	b.WriteString(text[end:])
	return b.String(), gaps
}

// A line wrap can split a street name as well as a search term. Map
// both ends back to the original page before returning a quotation.
func (f filter) matchStreet(text, day string) (history.StreetEvidence, bool) {
	if f.KeepBreaks {
		return f.roads.Match(text, day)
	}
	joined, gaps := joinBreaks(text)
	e, ok := f.roads.Match(joined, day)
	if len(gaps) == 0 {
		return e, ok
	}
	if !ok {
		return e, false
	}
	lo, hi := e.Start, e.End
	for _, g := range gaps {
		if g.pos <= lo {
			e.Start += g.size
		}
		if g.pos < hi {
			e.End += g.size
		}
	}
	e.Entity.Text = text[e.Start:e.End]
	return e, true
}

func (f filter) evaluate(r Receipt, p Page, i int) (Hit, bool) {
	count, excerpts, ok, approx := f.match(p.Text)
	return f.makeHit(r, p, i, count, excerpts, ok, approx)
}

func (f filter) makeHit(r Receipt, p Page, i, count int, excerpts []Excerpt, ok bool, approx int) (Hit, bool) {
	if !ok {
		return Hit{}, false
	}
	var road *history.StreetEvidence
	if f.roads != nil {
		evidence, ok := f.matchStreet(p.Text, r.Source.IssueDate)
		if !ok {
			return Hit{}, false
		}
		road = &evidence
		if f.Query == "" && evidence.End-evidence.Start <= 1024 {
			excerpts = append(excerpts, excerpt(p.Text, evidence.Start, evidence.End))
		}
	}
	h := Hit{ApproximateHits: approx, Receipt: r, Page: p.Number, PageSHA: snapshot.Hash([]byte(p.Text)), Size: len(p.Text), Hits: count, Excerpts: excerpts, Street: road}
	if r.Engine == "pdftext" || strings.Contains(r.Version, "pdftoppm") {
		h.PDFPage = r.FirstPage + i
	}
	if n := f.ExcerptOffset + len(excerpts); n < count {
		h.NextExcerpt = &n
	}

	return h, true
}

// Retain keys rather than page slices for large hit sets. Excerpts refer
// to the original page backing string. Keep at most one result window live.
type pageMatch struct {
	receipt *Receipt
	page    int
	hit     *Hit
}

func comparePages(a, b pageMatch) int {
	x, y := a.receipt.Source, b.receipt.Source
	return cmp.Or(strings.Compare(x.IssueDate, y.IssueDate), strings.Compare(x.Newspaper, y.Newspaper), strings.Compare(x.Edition, y.Edition), cmp.Compare(a.page, b.page), strings.Compare(a.receipt.CaptureID, b.receipt.CaptureID))
}

func search(ctx context.Context, root string, q Request) (Results, error) {
	f, err := makeFilter(root, q)
	if err != nil {
		return Results{}, err
	}
	out := Results{Rows: []Hit{}, Note: "One result per matching saved page and text edition. OCR and publisher text are untrusted and may be incorrect. Offsets are zero-based UTF-8 bytes with exclusive end. Lines start at 1. Issue dates describe editions. Street status refers to the first matched spelling only. A matching name does not locate the story in Barcelona. Verify the scan and rights."}
	seen := map[[4]string]bool{}
	var matches []pageMatch
	sel, err := f.selectPages(ctx, root, nil)
	if err != nil {
		return Results{}, err
	}
	out.Index, out.Stale = sel.info, sel.stale
	if sel.stale {
		out.Note += " Stale index bypassed. Run index_newspapers."
	}
	if q.OCR {
		out.Note += " Approximate matches can include unrelated words. The saved spelling is unchanged."
	}
	stats, err := f.visitMatches(ctx, root, sel, nil, func(r *Receipt, h Hit, _ string, _ string, _ int) error {
		ref := pageMatch{receipt: r, page: h.Page}
		if len(matches) < f.Limit {
			ref.hit = &h
		}
		matches = append(matches, ref)
		seen[[4]string{r.Source.Newspaper, r.Source.IssueDate, r.Source.Edition, strconv.Itoa(h.Page)}] = true
		out.Total++
		return nil
	})
	out.Captures, out.Pages = stats.Captures, stats.Pages
	if err != nil {
		return Results{}, err
	}
	out.Distinct = len(seen)
	slices.SortFunc(matches, comparePages)
	start := min(out.Total, q.Offset)
	window := matches[start:min(start+f.Limit, out.Total)]
	// Only re-read selected pages displaced by chronological ordering.
	need := map[string]map[int]*pageMatch{}
	var ids []string
	for i := range window {
		ref := &window[i]
		if ref.hit != nil {
			continue
		}
		key := ref.receipt.CaptureID
		if need[key] == nil {
			ids = append(ids, key)
			need[key] = map[int]*pageMatch{}
		}
		need[key][ref.page] = ref
	}
	if err := walkFiles(ctx, root, ids, indexInput, func(r Receipt, ps []Page) error {
		for i, p := range ps {
			if ref := need[r.CaptureID][p.Number]; ref != nil {
				h, ok := f.evaluate(r, p, i)
				if !ok {
					return fail("invalid_capture", "page changed while collecting excerpts")
				}
				ref.hit = &h
			}
		}
		return nil
	}); err != nil {
		return Results{}, err
	}
	for _, ref := range window {
		if ref.hit == nil {
			return Results{}, fail("invalid_capture", "missing result page")
		}
		out.Rows = append(out.Rows, *ref.hit)
	}
	if n := q.Offset + len(out.Rows); n < out.Total {
		out.Next = &n
	}
	if b, err := json.Marshal(out); err != nil || len(b) > 512<<10 {
		return Results{}, budget("reduce the newspaper search limit")
	}
	return out, nil
}
