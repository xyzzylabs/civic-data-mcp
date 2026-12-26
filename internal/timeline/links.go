package timeline

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/history"
)

type membership struct {
	row *Row
	m   Member
}

type group struct {
	Link
	members []membership
}

// A title can mention an earlier year than the publisher date. Use only
// the highest-priority date role. Conflicting years and ranges cannot
// establish a single year. No interval is expanded into a run of years.
func year(ds []history.Date) (string, string) {
	if len(ds) == 0 {
		return "", ""
	}
	first := ds[0]
	if len(first.Start) < 4 {
		return "", ""
	}
	y := first.Start[:4]
	for _, d := range ds {
		if datePriority(d) != datePriority(first) {
			continue
		}
		if !strings.HasPrefix(d.Start, y) || !strings.HasPrefix(d.End, y) {
			return "", ""
		}
	}
	return y, first.Role
}

func (g *group) add(h *Row, e history.Entity) {
	m := Member{ID: h.ID, Source: h.Source, Text: e.Text, Role: e.Role, Year: h.LinkYear, DateRole: h.LinkRole}
	g.members = append(g.members, membership{h, m})
}

func (g *group) summarize() {
	slices.SortFunc(g.members, func(a, b membership) int {
		if a.m.Year == "" && b.m.Year != "" {
			return 1
		}
		if b.m.Year == "" && a.m.Year != "" {
			return -1
		}
		return cmp.Or(strings.Compare(a.m.Year, b.m.Year), strings.Compare(a.m.ID, b.m.ID))
	})
	years := map[string]bool{}
	sources := map[string]bool{}
	for _, v := range g.members {
		m := v.m
		sources[m.Source] = true
		if m.Year != "" {
			if g.First == "" {
				g.First = m.Year
			}
			g.Last = m.Year
			years[m.Year] = true
		}
	}
	g.Sources = slices.Sorted(maps.Keys(sources))
	g.Records = len(g.members)
	g.YearCount = len(years)
	g.CrossYear = g.YearCount > 1
	// Preserve both endpoints and one example per source before filling
	// remaining slots. A heavily sampled year must not hide a second one.
	picked := map[string]bool{}
	add := func(m Member) {
		if len(g.Examples) < 8 && !picked[m.ID] {
			picked[m.ID] = true
			g.Examples = append(g.Examples, m)
		}
	}
	for _, v := range g.members {
		if years[v.m.Year] && (v.m.Year == g.First || v.m.Year == g.Last) {
			add(v.m)
			delete(years, v.m.Year)
		}
	}
	for _, v := range g.members {
		if sources[v.m.Source] {
			add(v.m)
			delete(sources, v.m.Source)
		}
	}
	for _, v := range g.members {
		add(v.m)
	}
	slices.SortStableFunc(g.Examples, func(a, b Member) int {
		if a.Year == "" && b.Year != "" {
			return 1
		}
		if b.Year == "" && a.Year != "" {
			return -1
		}
		return strings.Compare(a.Year, b.Year)
	})
}

func buildGroups(ctx context.Context, rows map[string]*Row) ([]*group, error) {
	nodes := map[string]*group{}
	var count int
	for _, record := range slices.Sorted(maps.Keys(rows)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h := rows[record]
		if h.Match == "ocr" {
			continue
		}
		seen := map[string]bool{}
		for _, e := range h.Mentions {
			if e.Role == "possible_repository_mark" || e.Basis == "ambiguous" {
				continue
			}
			basis := map[string]string{"street": "barcelona_street_code", "municipality": "ine_code", "organization": "same_name"}[e.Kind]
			if basis == "" {
				continue
			}
			value := e.Code
			if e.Kind == "organization" {
				if strings.ContainsAny(e.Name, "/;|@<>:") {
					continue
				}
				value = catalog.Normalize(e.Name)
				if !strings.Contains(value, " ") {
					continue
				}
			}
			k := e.Kind + ":" + value
			if value == "" || seen[k] {
				continue
			}
			seen[k] = true
			count++
			if count > 100000 {
				return nil, over("too many entity references, narrow the timeline query")
			}
			if nodes[k] == nil {
				nodes[k] = &group{Link: Link{ID: id("entity", k), Kind: e.Kind, Name: e.Name, Code: e.Code, Basis: basis}}
			}
			nodes[k].add(h, e)
		}
	}
	var groups []*group
	paired := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(nodes)) {
		n := nodes[key]
		if n.Kind != "organization" {
			continue
		}
		// Both ends must actually occur. Never union entire chains or attach
		// a reviewed variant to a document which did not contain that spelling.
		for _, variant := range history.OrganizationVariants(n.Name) {
			other := "organization:" + catalog.Normalize(variant.Name)
			if other <= key || nodes[other] == nil {
				continue
			}
			edge := &group{Link: Link{ID: id("pair", key, other), Kind: "organization", Name: n.Name, Basis: "reviewed_variant", Variant: &variant}}
			seen := map[string]bool{}
			for _, side := range []*group{n, nodes[other]} {
				for _, v := range side.members {
					if !seen[v.row.ID] {
						seen[v.row.ID] = true
						edge.members = append(edge.members, v)
					}
				}
			}
			if len(edge.members) > 1 {
				groups = append(groups, edge)
				paired[key], paired[other] = true, true
			}
		}
	}
	// A reviewed pair already includes both same-name subsets.
	for key, n := range nodes {
		if len(n.members) > 1 && !paired[key] {
			groups = append(groups, n)
		}
	}
	for _, g := range groups {
		g.summarize()
	}
	slices.SortFunc(groups, func(a, b *group) int {
		return cmp.Or(cmp.Compare(b.YearCount, a.YearCount), cmp.Compare(len(b.Sources), len(a.Sources)), cmp.Compare(b.Records, a.Records), strings.Compare(a.ID, b.ID))
	})
	return groups, nil
}

func (r *ranker) finish(ctx context.Context) (Results, error) {
	groups, err := buildGroups(ctx, r.records)
	if err != nil {
		return Results{}, err
	}
	dated := map[string]bool{}
	multi := map[string]bool{}
	for _, g := range groups {
		if g.CrossYear {
			r.out.CrossYear++
		} else if r.CrossYear {
			continue
		}
		r.out.LinkCount++
		for _, v := range g.members {
			if len(g.Sources) > 1 {
				multi[v.row.ID] = true
			}
			if g.CrossYear && v.m.Year != "" {
				dated[v.row.ID] = true
			}
			v.row.Groups = append(v.row.Groups, g.ID)
		}
	}
	var rows []*Row
	for _, h := range r.records {
		if r.CrossYear && !dated[h.ID] {
			continue
		}
		if multi[h.ID] {
			h.bonus(7, "multiple_sources")
		}
		if dated[h.ID] {
			h.bonus(5, "distinct_record_years")
		}
		if h.Type == "catalog" {
			h.Evidence.CatalogID = r.out.Coverage.CatalogID
		}
		r.out.BySource[h.Source]++
		rows = append(rows, h)
	}
	slices.SortFunc(rows, r.compare)
	r.out.Total = len(rows)
	start := min(len(rows), r.Offset)
	end := min(len(rows), start+r.Limit)
	if end < r.out.Total {
		r.out.Next = &end
	}
	wanted := map[string]bool{}
	for _, h := range rows[start:end] {
		r.out.Rows = append(r.out.Rows, *h)
		for _, key := range h.Groups {
			wanted[key] = true
		}
	}
	// Scores and links were calculated over all matching records. Return
	// summaries for the groups referenced by this page, including examples
	// beyond this page. Never drop a referenced link silently.
	for _, g := range groups {
		if wanted[g.ID] {
			r.out.Links = append(r.out.Links, g.Link)
		}
	}
	return r.out, nil
}
