package sourcefinder

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/eventsource"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/permission"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcepack"
)

type Target struct {
	Key      string   `json:"key" jsonschema:"One excluded archive label in the package."`
	Queries  []string `json:"queries,omitempty" jsonschema:"One or two public keyword expressions, e.g. translations. Otherwise derive from the source title."`
	Require  string   `json:"require_words,omitempty" jsonschema:"Require every word in the candidate title, description, place or work date before offering a capture. Not sent to publishers."`
	Category string   `json:"commons_category,omitempty" jsonschema:"Optional public Commons category name without namespace. Replaces Commons keyword discovery."`
	Start    string   `json:"category_start,omitempty" jsonschema:"Optional Commons category sort-key prefix."`
}
type Brief struct {
	PackageID string   `json:"package_id"`
	Targets   []Target `json:"targets,omitempty" jsonschema:"Up to two rejected labels. By default scan the first two in the verified package."`
	Limit     int      `json:"limit,omitempty" jsonschema:"Results per label, 1 to 12. Default 6."`
}
type PublicBrief struct {
	Brief
	Publishers []string `json:"publishers,omitempty" jsonschema:"Choose icgc, mdc, commons. Default all three."`
	DryRun     bool     `json:"dry_run,omitempty"`
	Refresh    bool     `json:"refresh,omitempty"`
}

type Alternative struct {
	Candidate
	Description string   `json:"description,omitempty"`
	Author      string   `json:"author,omitempty"`
	Rights      []string `json:"rights,omitempty"`
	SourceDate  string   `json:"source_date_statement,omitempty"`
	Matched     string   `json:"matched_query"`
}
type Gap struct {
	Target
	Cases      []permission.Link       `json:"permission_cases,omitempty"`
	Original   string                  `json:"original_capture_id"`
	RecordURL  string                  `json:"original_record_url"`
	Reason     string                  `json:"original_reason"`
	Status     string                  `json:"status"`
	Matches    int                     `json:"matches"`
	Filtered   int                     `json:"filtered_out"`
	Options    []Alternative           `json:"alternatives"`
	References []eventsource.Reference `json:"manual_leads,omitempty"`
	Attempts   []Attempt               `json:"attempts,omitempty"`
}
type Alternatives struct {
	PackageID  string   `json:"package_id"`
	Rows       []Gap    `json:"rows"`
	Remaining  []string `json:"unsearched_keys,omitempty"`
	Requests   int      `json:"requests"`
	Incomplete bool     `json:"incomplete_search"`
	DryRun     bool     `json:"dry_run,omitempty"`
	Note       string   `json:"note"`
}

func alternativeRules(_ string, s *jsonschema.Schema) {
	one, two, three, words := 1, 2, 3, 160
	max := 12.0
	s.Properties["package_id"].Pattern = snapshot.DigestPattern.String()
	s.Properties["limit"].Maximum = &max
	array := func(a *jsonschema.Schema, n int) {
		a.Type, a.Types, a.MinItems, a.MaxItems, a.UniqueItems = "array", nil, &one, &n, true
	}
	targets := s.Properties["targets"]
	array(targets, two)
	p := targets.Items.Properties
	p["key"].Pattern = label.String()
	array(p["queries"], two)
	p["queries"].Items.MaxLength = &words
	for _, k := range []string{"require_words", "commons_category", "category_start"} {
		p[k].MaxLength = &words
	}
	if a := s.Properties["publishers"]; a != nil {
		array(a, three)
		a.Items.Enum = []any{"icgc", "mdc", "commons"}
	}
}

func LocalAlternatives() module.Tool {
	return contracts.Contextual("find_source_alternatives", "Verify a partial source package and find different works for excluded images using saved records. No requests, writes or automatic substitution.", func(ctx context.Context, root string, q Brief) (Alternatives, error) {
		return alternatives(ctx, root, PublicBrief{Brief: q}, nil)
	}, alternativeRules)
}
func OnlineAlternatives() module.Tool {
	return contracts.Contextual("search_source_alternatives", "Search ICGC, MDC and Commons for alternatives to excluded package images. Preview derived public terms with dry_run. Saves metadata only. Never substitutes media.", func(ctx context.Context, root string, q PublicBrief) (Alternatives, error) {
		return alternatives(ctx, root, q, archiveimage.Discover)
	}, alternativeRules)
}

type briefRow struct {
	Gap
	routes []archiveimage.Search
}
type exclusions struct {
	records []archiveimage.Page
	assets  map[string]bool
}

func derive(title string) string {
	title = strings.TrimSuffix(strings.TrimSuffix(title, ".jpg"), ".jpeg")
	var terms []string
	for _, w := range strings.Fields(catalog.Normalize(title)) {
		switch w {
		case "a", "de", "en", "el", "la", "the", "of", "and", "in", "i", "del", "jpg", "jpeg", "png":
			continue
		}
		if len(terms) >= 10 || len(strings.Join(terms, " "))+1+len(w) > 140 {
			break
		}
		terms = append(terms, w)
	}
	return strings.Join(terms, " ")
}

// For a public Commons record, a short subject category sharing a distinctive
// title word can be more useful than English full text. It never proves a match.
func subjectCategory(ctx context.Context, r archiveimage.Record) (string, string) {
	title := strings.Fields(derive(r.Title))
	if len(title) < 2 {
		return "", ""
	}
	for _, cat := range r.Categories {
		terms := strings.Fields(catalog.Normalize(cat))
		if len(terms) < 2 || len(terms) > 3 {
			continue
		}
		overlap := 0
		for _, w := range terms {
			if len([]rune(w)) >= 5 && slices.Contains(title, w) {
				overlap++
			}
		}
		// Shared first syllable allows a related spelling in a second
		// language only when another whole subject word also matches.
		related := len([]rune(title[0])) >= 5 && len([]rune(terms[0])) >= 5 && string([]rune(title[0])[:2]) == string([]rune(terms[0])[:2])
		if overlap < len(terms)-1 || overlap < 2 && !related {
			continue
		}
		first := strings.Fields(r.Title)[0]
		if catalog.Normalize(first) != title[0] {
			first = title[0]
		}
		if _, err := preview(ctx, archiveimage.Search{Archive: "commons", Category: cat, Start: first}); err == nil {
			return cat, first
		}
	}
	return "", ""
}

func prepareBrief(ctx context.Context, pack sourcepack.Result, pages []archiveimage.Page, q PublicBrief) ([]briefRow, exclusions, []string, error) {
	var jobs []briefRow
	var remaining []string
	deny := exclusions{assets: map[string]bool{}}
	byID := map[string]archiveimage.Page{}
	for _, p := range pages {
		byID[p.ID] = p
	}
	targets := map[string]Target{}
	for _, t := range q.Targets {
		if _, ok := targets[t.Key]; ok {
			return nil, deny, nil, invalid("duplicate target")
		}
		targets[t.Key] = t
	}
	for _, item := range pack.Items {
		if item.SHA != "" {
			deny.assets[item.SHA] = true
		}
		if item.Direct != nil && item.Direct.OriginalID != "" {
			if original, ok := byID[item.Direct.OriginalID]; ok && len(original.Rows) == 1 {
				deny.records = append(deny.records, original)
			}
		}
		if item.Kind != "archive_image" {
			continue
		}
		p, ok := byID[item.ID]
		if !ok {
			return nil, deny, nil, &snapshot.Error{Code: "capture_not_found", Message: "source disappeared from the package store"}
		}
		if len(p.Rows) == 1 {
			deny.records = append(deny.records, p)
		}
		if item.Replacement != nil {
			if original, ok := byID[item.Replacement.OriginalID]; ok && len(original.Rows) == 1 {
				deny.records = append(deny.records, original)
			}
		}
		if item.Status != "rights_review_required" || len(p.Rows) != 1 || p.PublisherTotal != nil && p.Archive != "commons" {
			continue
		}
		t, selected := targets[item.Key]
		if len(q.Targets) > 0 && !selected || len(jobs) == 2 {
			remaining = append(remaining, item.Key)
			continue
		}
		delete(targets, item.Key)
		t.Key = item.Key
		if len(t.Queries) == 0 {
			t.Queries = []string{derive(p.Rows[0].Title)}
		}
		if t.Start != "" && t.Category == "" {
			return nil, deny, nil, invalid("category_start requires commons_category")
		}
		useCommons := slices.Contains(q.Publishers, "commons")
		if t.Category == "" && p.Archive == "commons" && useCommons {
			t.Category, t.Start = subjectCategory(ctx, p.Rows[0])
		}
		if t.Require != "" && catalog.Normalize(t.Require) == "" {
			return nil, deny, nil, invalid("require_words must contain words")
		}
		if t.Category != "" {
			if len(q.Publishers) > 0 && !useCommons {
				return nil, deny, nil, invalid("category requires commons")
			}
			if _, err := preview(ctx, archiveimage.Search{Archive: "commons", Category: t.Category, Start: t.Start}); err != nil {
				return nil, deny, nil, err
			}
		}
		job := briefRow{Gap: Gap{Target: t, Original: item.ID, RecordURL: item.RecordURL, Reason: item.Reason}}
		for i, term := range t.Queries {
			if strings.TrimSpace(term) != term || catalog.Normalize(term) == "" {
				return nil, deny, nil, invalid("specify plain public words for this label")
			}
			if _, err := preview(ctx, archiveimage.Search{Archive: "icgc", Query: term}); err != nil {
				return nil, deny, nil, err
			}
			for _, a := range q.Publishers {
				route := archiveimage.Search{Archive: a, Query: term, Limit: 12}
				if a == "commons" && t.Category != "" {
					if i > 0 {
						continue
					}
					route.Query, route.Category, route.Start = "", t.Category, t.Start
				}
				if _, err := preview(ctx, route); err != nil {
					return nil, deny, nil, err
				}
				job.routes = append(job.routes, route)
			}
		}
		refs, err := eventsource.ReuseLeads(t.Queries)
		if err != nil {
			return nil, deny, nil, err
		}
		job.References = refs
		jobs = append(jobs, job)
	}
	if len(targets) != 0 {
		return nil, deny, nil, invalid("select only single-record archive images rejected for rights review")
	}
	return jobs, deny, remaining, nil
}

func alternatives(ctx context.Context, root string, q PublicBrief, fetch discover) (Alternatives, error) {
	if q.Limit == 0 {
		q.Limit = 6
	}
	if fetch != nil {
		if len(q.Publishers) == 0 {
			q.Publishers = []string{"icgc", "mdc", "commons"}
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, searchBudget)
		defer cancel()
	}
	report := Alternatives{PackageID: q.PackageID, Rows: []Gap{}, DryRun: q.DryRun, Note: "A match is a different work. Check the event, viewpoint, date, resolution and credit. Manual leads are references only. Use capture_archive_image explicitly, then build_source_package with reviewed replacements. No original has been cleared or changed."}
	pack, err := sourcepack.Verify(ctx, root, q.PackageID)
	if err != nil {
		return Alternatives{}, err
	}
	pages, err := archiveimage.Inventory(ctx, root)
	if err != nil {
		return Alternatives{}, err
	}
	jobs, deny, rest, err := prepareBrief(ctx, pack, pages, q)
	if err != nil {
		return Alternatives{}, err
	}
	report.Remaining = rest
	if len(jobs) > 0 {
		links, err := permission.Related(ctx, root)
		if err != nil {
			return Alternatives{}, err
		}
		for i := range jobs {
			j := &jobs[i]
			for _, link := range links[j.Original] {
				if link.Key == j.Key && len(j.Cases) < 10 {
					j.Cases = append(j.Cases, link)
				}
			}
		}
	}
	s := newSession(pages, fetch)
	for i := range jobs {
		if fetch == nil {
			break
		}
		j := &jobs[i]
		for _, route := range j.routes {
			_, a, err := s.request(ctx, root, OnlineRequest{DryRun: q.DryRun, Refresh: q.Refresh}, route)
			if err != nil {
				return Alternatives{}, err
			}
			j.Attempts = append(j.Attempts, a)
		}
		options, _ := rankAlternatives(j.Target, s, deny)
		count := 0
		for _, opt := range options {
			if opt.Inspect == nil || !slices.Contains(q.Publishers, opt.Archive) {
				continue
			}
			_, a, err := s.request(ctx, root, OnlineRequest{DryRun: q.DryRun, Refresh: q.Refresh}, *opt.Inspect)
			if err != nil {
				return Alternatives{}, err
			}
			j.Attempts = append(j.Attempts, a)
			count++
			if count == 2 {
				break
			}
		}
	}
	for _, j := range jobs {
		if err := ctx.Err(); err != nil {
			return Alternatives{}, err
		}
		options, filtered := rankAlternatives(j.Target, s, deny)
		j.Matches, j.Filtered = len(options), filtered
		j.Options = options[:min(q.Limit, len(options))]
		j.Status = "no_eligible_alternative"
		for _, a := range j.Attempts {
			if a.Status == "planned" {
				j.Status = "planned"
			}
			if a.Error != "" {
				j.Status = "search_incomplete"
				break
			}
		}
		if len(options) > 0 {
			switch options[0].Status {
			case "saved_image":
				j.Status = "review_replacement"
			case "eligible_metadata":
				j.Status = "preview_available"
			}
		}
		report.Rows = append(report.Rows, j.Gap)
	}
	report.Requests, report.Incomplete = s.requests, s.incomplete
	if b, err := json.Marshal(report); err != nil || len(b) > 512<<10 {
		return Alternatives{}, &snapshot.Error{Code: "budget_exceeded", Message: "reduce limit or select one label"}
	}
	return report, nil
}
