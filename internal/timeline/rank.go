package timeline

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/history"
)

type ranker struct {
	Request
	resolver   *history.Resolver
	focus      history.Entity
	normalized string
	out        Results
	records    map[string]*Row
}

func newRanker(q Request, x *history.Resolver) *ranker {
	e, names := x.Resolve(q.Query, q.Kind)
	out := Results{Rows: []Row{}, Links: []Link{}, BySource: map[string]int{}, Alternatives: names, NameEvidence: x.NameEvidence(e), Note: "Offline matches only. Scores rank evidence, not identity. Years describe records or explicit mentions, never an entity's operating dates. Check date roles, possible repository marks, publisher credits, rights and original scans. Catalog metadata is not observed data."}
	return &ranker{Request: q, resolver: x, focus: e, normalized: catalog.Normalize(q.Query), out: out, records: map[string]*Row{}}
}

func id(parts ...string) string {
	key, _ := json.Marshal(parts)
	return snapshot.Hash(key)
}

func (r *ranker) relevant(e history.Entity) bool {
	if r.Kind != "" && e.Kind != r.Kind {
		return false
	}
	if r.focus.Kind == "" {
		return true
	}
	if r.focus.Kind != e.Kind {
		return false
	}
	if e.Kind != "organization" {
		return r.focus.Code != "" && r.focus.Code == e.Code
	}
	name := catalog.Normalize(e.Name)
	if name == r.normalized {
		return true
	}
	for _, a := range r.out.Alternatives {
		if catalog.Normalize(a) == name {
			return true
		}
	}
	return false
}

// A field boundary cannot create a phrase. Match aliases only through a
// resolved mention, never by concatenating all the alternative names.
func (r *ranker) lexical(title string, fields []string) string {
	if catalog.Normalize(title) == r.normalized {
		return "exact_label"
	}
	whole := " " + r.normalized + " "
	var text strings.Builder
	for _, s := range fields {
		field := " " + catalog.Normalize(s) + " "
		if strings.Contains(field, whole) {
			return "phrase"
		}
		text.WriteString(field)
	}
	if r.Mode == "phrase" {
		return ""
	}
	for _, w := range strings.Fields(r.normalized) {
		if !strings.Contains(text.String(), " "+w+" ") {
			return ""
		}
	}
	return "all_words"
}

func dateCompare(a, b history.Date) int {
	return cmp.Or(cmp.Compare(datePriority(a), datePriority(b)), strings.Compare(a.Start, b.Start), strings.Compare(a.End, b.End), strings.Compare(a.Field, b.Field), strings.Compare(a.Text, b.Text))
}
func datePriority(d history.Date) int {
	if d.Role == "mention" {
		return 1
	}
	return 0
}

func (r *ranker) window(ds []history.Date) []history.Date {
	ds = slices.DeleteFunc(ds, func(d history.Date) bool { return d.End < r.From || r.Until != "" && d.Start > r.Until })
	return ds
}

func (h *Row) bonus(n int, why string) {
	h.Score += n
	h.Reasons = append(h.Reasons, why)
}

func (r *ranker) add(h Row, fields []string) error {
	// Filtering must not hide a conflict or promote a secondary year.
	slices.SortFunc(h.Dates, dateCompare)
	y, role := year(h.Dates)
	h.Dates = r.window(slices.Compact(h.Dates))
	if shown, shownRole := year(h.Dates); shown == y && shownRole == role {
		h.LinkYear, h.LinkRole = y, role
	}
	if (r.From != "" || r.Until != "") && len(h.Dates) == 0 {
		return nil
	}
	if h.Source != newspaper {
		h.Match = r.lexical(h.Title, fields)
	}
	// Keep only actual wording relevant to the requested entity. In particular
	// a publisher name containing Barcelona is not itself a city mention.
	var mentions []history.Entity
	seen := map[[4]string]bool{}
	known := false
	for _, e := range h.Mentions {
		if !r.relevant(e) || e.Basis == "ambiguous" || len(e.Text) > 1024 || len(e.Name) > 1024 {
			continue
		}
		key := [4]string{e.Kind, e.Code, catalog.Normalize(e.Name), e.Role}
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(mentions) >= 64 {
			return over("more than 64 matching entities per record, narrow the name or kind")
		}
		e.Text = strings.Clone(e.Text)
		e.Name = strings.Clone(e.Name)
		mentions = append(mentions, e)
		if e.Role != "possible_repository_mark" {
			known = true
		}
	}
	h.Mentions = mentions
	if r.Kind != "" && (!known || h.Match == "ocr") {
		return nil
	}
	if r.focus.Kind != "" {
		if r.normalized == r.focus.Code && r.focus.Code != "" {
			if !known || h.Match == "ocr" {
				return nil
			}
			h.Match = "code"
		} else if h.Match == "" || h.Match == "variant" || h.Match == "all_words" {
			if !known {
				return nil
			}
			h.Match = "variant"

		}
		if !known && r.focus.Kind == "street" && h.Match != "ocr" {
			return nil
		}
	}
	if h.Match == "" {
		return nil
	}
	switch h.Match {
	case "exact_label", "code":
		h.bonus(110, h.Match)
	case "phrase":
		h.bonus(100, h.Match)
	case "variant":
		h.bonus(90, h.Match)
	case "all_words":
		h.bonus(75, h.Match)
	case "ocr":
		h.bonus(50, h.Match)
	default:
		return invalid("unknown match class")
	}
	if known && h.Match != "ocr" {
		h.bonus(6, "recognized_name")
	} else if r.focus.Kind != "" && len(mentions) == 0 && h.Match != "ocr" {
		h.bonus(-20, "literal_only")
	}
	if len(h.Dates) > 0 {
		if h.Dates[0].Role == "mention" {
			h.bonus(2, "date_mention")
		} else {
			h.bonus(5, "record_date")
		}
	}
	if h.Source == newspaper {
		h.bonus(4, "page_text")
	}
	if h.Evidence.Cell != nil {
		h.bonus(4, "verified_cell")
	}
	if h.Source == data && h.Evidence.Cell == nil {
		h.bonus(-12, "metadata_only")
	}
	if !known && len(mentions) > 0 {
		h.bonus(-30, "possible_repository_mark")
	}
	if len(h.Dates) > 32 {
		return over("more than 32 dates on a result, narrow the period")
	}
	if t := []rune(h.Title); len(t) > 360 {
		h.Title = string(t[:359]) + "…"
	}
	h.Observations = 1
	if prev := r.records[h.ID]; prev != nil {
		prev.Observations++
		if prev.Score > h.Score || prev.Score == h.Score && prev.Evidence.Capture <= h.Evidence.Capture {
			return nil
		}
		h.Observations = prev.Observations
	} else if len(r.records) >= maxMatches {
		return over("more than 20000 timeline matches, narrow the period or query")
	}
	r.records[h.ID] = &h
	return nil
}

func chronological(a, b *Row) int {
	if len(a.Dates) == 0 && len(b.Dates) == 0 {
		return 0
	}
	if len(a.Dates) == 0 {
		return 1
	}
	if len(b.Dates) == 0 {
		return -1
	}
	return cmp.Or(strings.Compare(a.Dates[0].Start, b.Dates[0].Start), strings.Compare(a.Dates[0].End, b.Dates[0].End))
}
func (r *ranker) compare(a, b *Row) int {
	time, score := chronological(a, b), cmp.Compare(b.Score, a.Score)
	if r.Order == "chronological" {
		time, score = score, time
	}
	return cmp.Or(score, time, strings.Compare(a.Source, b.Source), strings.Compare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
}
