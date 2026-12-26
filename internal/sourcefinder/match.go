package sourcefinder

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func identity(a, id string) string {
	if a == "commons" {
		id = strings.ReplaceAll(id, "_", " ")
	}
	return a + "/" + id
}

// Neither upload time nor a date assigned during digitization is a work date.
func lexical(n Need, title string, fields ...string) string {
	title = catalog.Normalize(title)
	query := catalog.Normalize(n.Query + " " + n.Place)
	text := " " + title + " " + catalog.Normalize(strings.Join(fields, " ")) + " "
	for _, t := range strings.Fields(query) {
		if !strings.Contains(text, " "+t+" ") {
			return ""
		}
	}
	if title == query {
		return "title"
	}
	if strings.Contains(" "+title+" ", " "+catalog.Normalize(n.Query)+" ") {
		return "title_phrase"
	}
	return "all_words"
}

func descriptions(ctx context.Context, root string, needs []Need) ([][]Candidate, error) {
	out := make([][]Candidate, len(needs))
	count := 0
	err := archives.VisitDescriptions(ctx, root, "", "", "", func(a archives.Archive, r archives.Receipt, item archives.Item) error {
		if a.ID == "icgc" || a.ID == "mdc" {
			return nil
		}
		title := strings.Join(item.Titles, " ")
		fields := []string{strings.Join(item.Creators, " "), strings.Join(item.Coverage, " "), strings.Join(item.Subjects, " "), strings.Join(item.Dates, " ")}
		for i, n := range needs {
			how := lexical(n, title, fields...)
			if how == "" {
				continue
			}
			count++
			if count > 20000 {
				return &snapshot.Error{Code: "budget_exceeded", Message: "narrow the archive keywords"}
			}
			out[i] = append(out[i], Candidate{Archive: a.ID, Identifier: item.ID, Title: title, RecordURL: item.Link, Metadata: r.CaptureID, Access: r.AccessDate, Origin: "saved", Match: how, Status: "metadata_only", Reason: "Archive description only. No approved image route."})
		}
		return ctx.Err()
	})
	return out, err
}

type locations struct {
	conflicts, live map[string]bool
}

func describe(p archiveimage.Page, r archiveimage.Record, loc locations) Candidate {
	c := Candidate{Archive: p.Archive, Identifier: r.Identifier, Title: r.Title, RecordURL: r.RecordURL, WorkDate: r.WorkDate, Access: p.AccessDate, Metadata: p.Metadata, License: r.License, Origin: "saved"}
	if loc.live[p.ID] {
		c.Origin = "online"
	}
	switch {
	case loc.conflicts[p.Archive+"/"+r.Identifier]:
		c.Status = "rights_conflict"
		c.Reason = "Competing saved rights statements or attribution. Inspect the records."
	case (p.Archive == "icgc" || p.Archive == "mdc") && p.PublisherTotal != nil:
		c.Status = "inspect_metadata"
		c.Inspect = &archiveimage.Search{Archive: p.Archive, Identifier: r.Identifier}
		c.Reason = r.Review
	case r.PDMReview:
		c.Status = "inspect_metadata"
		c.Inspect = &archiveimage.Search{Archive: p.Archive, Identifier: r.Identifier, RightsDetail: true}
		c.Reason = "A category is not a grant. Inspect the complete publisher revision."
	case !r.Eligible:
		c.Status = "rights_review_required"
		c.Reason = r.Review
	case p.Image != nil:
		c.Status = "saved_image"
		c.Image, c.SHA, c.Width, c.Height = p.ID, p.Image.SHA, p.Image.Width, p.Image.Height
	default:
		c.Status = "eligible_metadata"
		c.Preview = &archiveimage.Capture{Archive: p.Archive, Identifier: r.Identifier, Metadata: p.ID, DryRun: true}
		if p.Archive != "commons" && r.Width > 1024 {
			c.Preview.Width = 1024
		}
	}
	return c
}

var relevance = map[string]int{"identity": 6, "title": 5, "title_phrase": 4, "all_words": 3, "publisher": 2}
var availability = map[string]int{"saved_image": 6, "eligible_metadata": 5, "rights_conflict": 4, "rights_review_required": 3, "inspect_metadata": 2, "metadata_only": 1}

// Merge a hit on a catalog summary with any verified copy of that identity.
// Preserve distinct saved renditions so a caller can choose the desired bytes.
func match(n Need, pages []archiveimage.Page, other []Candidate, loc locations, hits map[string]bool) []Candidate {
	type group struct {
		how   string
		best  Candidate
		files map[string]Candidate
	}
	groups := map[string]*group{}
	add := func(c Candidate) {
		k := identity(c.Archive, c.Identifier)
		g := groups[k]
		if g == nil {
			g = &group{}
			groups[k] = g
		}
		if n.Archive != "" && identity(n.Archive, n.Identifier) == k {
			g.how = "identity"
		}
		if relevance[c.Match] > relevance[g.how] {
			g.how = c.Match
		}
		if g.how == "" && hits[k] {
			g.how = "publisher"
		}
		if c.Image != "" {
			if g.files == nil {
				g.files = map[string]Candidate{}
			}
			if old, ok := g.files[c.SHA]; !ok || c.Image < old.Image {
				g.files[c.SHA] = c
			}
		}
		b := g.best
		if better := cmp.Compare(availability[c.Status], availability[b.Status]); better > 0 || better == 0 && (c.Access > b.Access || c.Access == b.Access && c.Metadata < b.Metadata) {
			g.best = c
		}
	}
	for _, c := range other {
		add(c)
	}
	for _, p := range pages {
		for _, r := range p.Rows {
			c := describe(p, r, loc)
			c.Match = lexical(n, r.Title, r.Description, r.Author, r.Place, r.WorkDate)
			add(c)
		}
	}
	out := []Candidate{}
	for _, g := range groups {
		if g.how == "" {
			continue
		}
		if len(g.files) == 0 {
			c := g.best
			c.Match = g.how
			if c.Match == "publisher" {
				// A publisher may return material related to the topic without
				// describing the requested subject. Do not propose acquiring it.
				c.Preview = nil
				if c.Reason == "" {
					c.Reason = "Publisher lead only. Verify the subject against the catalog record."
				}
			}
			out = append(out, c)
		} else {
			for _, c := range g.files {
				c.Match = g.how
				out = append(out, c)
			}
		}
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(relevance[b.Match], relevance[a.Match]), cmp.Compare(availability[b.Status], availability[a.Status]), strings.Compare(a.Archive, b.Archive), strings.Compare(a.Identifier, b.Identifier), strings.Compare(a.Image, b.Image))
	})
	// Preserve every explicit identity first, then surface the best textual
	// result per archive before allowing one collection to fill the window.
	// Publisher-only leads never displace a textual match.
	seen := map[string]bool{}
	first := make([]Candidate, 0, len(out))
	var rest []Candidate
	for _, c := range out {
		if c.Match == "identity" || c.Match != "publisher" && !seen[c.Archive] {
			first = append(first, c)
			seen[c.Archive] = true
		} else {
			rest = append(rest, c)
		}
	}
	return append(first, rest...)
}

func isSaved(n Need, c []Candidate) bool {
	for _, v := range c {
		if v.Status == "saved_image" && (v.Match == "identity" || n.Archive == "" && v.Match != "publisher") {
			return true
		}
	}
	return false
}
func state(n Need, c []Candidate, limit int, steps []Attempt) string {
	if len(c) == 0 {
		status := "missing"
		for _, a := range steps {
			if a.Error != "" {
				return "search_incomplete"
			}
			if a.Status == "planned" {
				status = "planned"
			}
		}
		return status
	}
	if c[0].Match == "identity" && c[0].Image != "" && (len(c) == 1 || c[1].Match != "identity") {
		return "ready"
	}
	c = c[:min(len(c), limit)]
	if isSaved(n, c) {
		return "choose_image"
	}
	for _, v := range c {
		if v.Preview != nil {
			return "preview_available"
		}
	}
	return "review"
}
