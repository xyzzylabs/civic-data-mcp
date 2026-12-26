package sourcefinder

import (
	"cmp"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcepack"
)

func (e exclusions) blocks(p archiveimage.Page, r archiveimage.Record) bool {
	if p.Image != nil && e.assets[p.Image.SHA] {
		return true
	}
	for _, old := range e.records {
		original := old.Rows[0]
		if sourcepack.SameWork(old.Archive, original, p.Archive, r) {
			return true
		}
	}
	return false
}

func rankAlternatives(t Target, s *session, deny exclusions) ([]Alternative, int) {
	loc := s.locations()
	// Use the best available version per identity, never inherit an approval
	// from an unrelated edition or the text of a less specific catalog summary.
	type group struct {
		options map[string]Alternative
		exact   bool
		matched bool
		blocked bool
	}
	groups := map[string]*group{}
	for _, p := range s.pages {
		for _, r := range p.Rows {
			how, matched := "", ""
			for _, query := range t.Queries {
				h := lexical(Need{Query: query}, r.Title, r.Description, r.WorkDate, r.Place)
				if relevance[h] > relevance[how] {
					how, matched = h, query
				}
			}
			k := identity(p.Archive, r.Identifier)
			g := groups[k]
			if g == nil {
				g = &group{}
				groups[k] = g
			}
			if how != "" {
				g.matched = true
			}
			c := describe(p, r, loc)
			partial := c.Status == "inspect_metadata"
			if !partial && !g.exact {
				g.exact = true
				g.options = nil
			}
			if deny.blocks(p, r) {
				g.blocked = true
			}
			if g.blocked || g.exact && partial || how == "" {
				continue
			}
			if t.Require != "" && lexical(Need{Query: t.Require}, r.Title, r.Description, r.WorkDate, r.Place) == "" {
				continue
			}
			c.Match = how
			if g.options == nil {
				g.options = map[string]Alternative{}
			}
			prev := g.options[c.SHA]
			if prev.Access > c.Access || prev.Access == c.Access && prev.Metadata != "" && prev.Metadata <= c.Metadata {
				continue
			}
			g.options[c.SHA] = Alternative{Candidate: c, Matched: matched, Description: r.Description, Author: r.Author, Rights: r.Rights, SourceDate: r.DateStatement}
		}
	}
	result := []Alternative{}
	filtered := 0
	for _, g := range groups {
		if g.blocked || len(g.options) == 0 {
			if g.matched {
				filtered++
			}
			continue
		}
		for sha, v := range g.options {
			if sha == "" && len(g.options) > 1 {
				continue
			}
			result = append(result, v)
		}
	}
	score := func(a Alternative) int {
		switch {
		case a.Image != "":
			return 5
		case a.Preview != nil:
			return 4
		case a.Inspect != nil && a.Inspect.RightsDetail:
			return 3
		case a.Inspect != nil:
			return 2
		}
		return 1
	}
	slices.SortFunc(result, func(a, b Alternative) int {
		return cmp.Or(cmp.Compare(score(b), score(a)), cmp.Compare(relevance[b.Match], relevance[a.Match]), strings.Compare(a.Archive, b.Archive), strings.Compare(a.Identifier, b.Identifier), strings.Compare(a.Image, b.Image))
	})
	return result, filtered
}
