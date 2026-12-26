package indicators

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type FindQuery struct {
	Question    string   `json:"question" jsonschema:"One measurement and one published place or supported network. English, Catalan, Spanish or Russian."`
	Place       string   `json:"place,omitempty" jsonschema:"Optional full place or network name. Conflicting places require review."`
	Period      string   `json:"period,omitempty" jsonschema:"latest (default), all, YYYY or YYYY-MM. Must agree with any period in the question."`
	Measurement string   `json:"measurement,omitempty" jsonschema:"Optional measurement ID to narrow the intent. Cannot override a contrary question."`
	CatalogID   string   `json:"catalog_id,omitempty" jsonschema:"Defaults to the only saved portal catalog."`
	Directories []string `json:"directory_ids,omitempty" jsonschema:"Publisher directories. Defaults to all saved directories, up to 24."`
	Minimum     int      `json:"min_usable_percent,omitempty" jsonschema:"Passed to select_source. Default 100."`
}

type SourceMatch struct {
	Reference
	Capture  string   `json:"capture_id,omitempty"`
	Evidence []string `json:"matched_by"`
	Fields   []string `json:"fields,omitempty"`
	Windows  int      `json:"matching_windows"`
}

type FoundSource struct {
	Version        string           `json:"version"`
	Request        FindQuery        `json:"request"`
	Status         string           `json:"status"`
	Measurement    string           `json:"measurement,omitempty"`
	Place          string           `json:"place,omitempty"`
	Period         string           `json:"period"`
	Unresolved     []string         `json:"unresolved_terms,omitempty"`
	Reasons        []string         `json:"reasons"`
	Warnings       []string         `json:"warnings,omitempty"`
	CatalogSources int              `json:"catalog_sources"`
	Windows        int              `json:"sample_windows"`
	Total          int              `json:"total"`
	Matches        []SourceMatch    `json:"matches" jsonschema:"Up to ten catalog suggestions, with verified local scope first. Suggestions are never a decision."`
	Selection      *SourceSelection `json:"selection,omitempty" jsonschema:"Exact select_source result, including the generated request. Absent when discovery did not establish comparable candidates."`
	SelectedID     string           `json:"selected_source_id,omitempty"`
	Note           string           `json:"note"`
	Digest         string           `json:"result_sha256,omitempty"`
}

func findRules(_ string, s *jsonschema.Schema) {
	p := s.Properties
	one, maxQuestion, maxDir := 1, 240, 24
	p["question"].MinLength, p["question"].MaxLength = &one, &maxQuestion
	p["catalog_id"].Pattern = snapshot.DigestPattern.String()
	p["measurement"].Pattern = keyPattern.String()
	p["directory_ids"].MinItems, p["directory_ids"].MaxItems = &one, &maxDir
	p["directory_ids"].Items.Pattern = snapshot.DigestPattern.String()
	p["period"].Pattern = "^(latest|all|[0-9]{4}(-[0-9]{2})?)$"
	low, high := 1., 100.
	p["min_usable_percent"].Minimum, p["min_usable_percent"].Maximum = &low, &high
}

func (e library) findSource(ctx context.Context, root string, q FindQuery) (FoundSource, error) {
	entries, inventory, err := e.loadFind(ctx, root, &q)
	if err != nil {
		return FoundSource{}, err
	}
	return e.findSaved(ctx, root, q, entries, inventory)
}

func (e library) loadFind(ctx context.Context, root string, q *FindQuery) ([]SemanticSource, []sampleWindow, error) {
	if catalog.Normalize(q.Question) == "" || utf8.RuneCountInString(q.Question) > 240 || strings.IndexFunc(q.Question, unicode.IsControl) >= 0 ||
		q.Place != "" && (!clean(q.Place) || catalog.Normalize(q.Place) == "") || q.Measurement != "" && !keyPattern.MatchString(q.Measurement) ||
		q.Period != "" && !validFindPeriod(q.Period) || q.Minimum < 0 || q.Minimum > 100 {
		return nil, nil, invalid("use one short question, a published place or network and a valid reporting period")
	}
	request := SelectionQuery{CatalogID: q.CatalogID, Directories: q.Directories, Minimum: q.Minimum}
	if err := findScope(root, &request); err != nil {
		return nil, nil, err
	}
	q.CatalogID, q.Directories = request.CatalogID, request.Directories
	entries, _, err := e.collect(ctx, root, &Scope{CatalogID: q.CatalogID, Directories: q.Directories})
	if err != nil {
		return nil, nil, err
	}
	annotateAggregates(entries)
	inventory, err := findInventory(ctx, root)
	return entries, inventory, err
}

func (e library) findSaved(ctx context.Context, root string, q FindQuery, entries []SemanticSource, inventory []sampleWindow) (FoundSource, error) {
	request := SelectionQuery{CatalogID: q.CatalogID, Directories: q.Directories, Minimum: q.Minimum}
	o := FoundSource{Version: "find-source/v1", Request: q, Status: "review_required", CatalogSources: len(entries), Windows: len(inventory), Matches: []SourceMatch{},
		Note: "Local vocabulary and saved projections only. Search suggestions do not establish coverage. Use the selection only when status is selected. Verify scope, suppressed values and definitions."}
	views := catalogWindows(entries, inventory)
	o.interpret(views)
	ready := o.discover(entries, views)
	if len(o.Reasons) == 0 {
		if len(request.Directories) == 0 {
			addReason(&o.Reasons, "publisher_directories_required")
		}
		if len(ready) < 2 {
			addReason(&o.Reasons, "insufficient_saved_candidates")
		}
		if len(ready) > 8 {
			addReason(&o.Reasons, "too_many_candidates")
		}
	}
	if len(o.Reasons) == 0 {
		request.Measurement, request.Period = o.Measurement, o.Period
		if reason := planWindows(&request, ready); reason != "" {
			addReason(&o.Reasons, reason)
		} else if raw, err := json.Marshal(request); err != nil || len(raw) > module.MaxRequest {
			addReason(&o.Reasons, "selection_request_too_large")
		} else {
			// Use exactly the same engine as the standalone tool. Reuse the
			// already verified inventory of catalog entries, never cached values.
			chosen, err := e.runSelection(ctx, root, request, entries)
			if err != nil {
				return FoundSource{}, err
			}
			o.Selection = &chosen
			o.Status, o.SelectedID = chosen.Status, chosen.SelectedID
			o.Reasons, o.Warnings = chosen.Reasons, chosen.Warnings
		}
	}
	if o.Selection == nil && o.Total == 0 {
		o.Status = "no_match"
		addReason(&o.Reasons, "no_catalog_match")
	}
	var err error
	o.Digest, err = seal(o)
	return o, err
}

// Rank metadata for inspection separately from the admission checks. Never
// restrict the decision to the display limit or authorize it with a title hit.
func (o *FoundSource) discover(entries []SemanticSource, views []sampleView) []sampleView {
	type ranked struct {
		match SourceMatch
		rank  int
	}
	var results []ranked
	var ready []sampleView
	place := placeKey(o.Place)
	normalized := catalog.Normalize(o.Request.Question)
	terms := words(normalized)
	families := subjects(normalized)
	// A requested portal or enabled regional alias can rank metadata, even
	// when the store has no observations for that place. Neither is row proof.
	portals := map[string]bool{}
	for _, s := range entries {
		portals[s.Portal] = true
	}
	preferred := map[string]bool{}
	if place != "" {
		preferred[catalog.CitySlug(place)] = true
	}
	for word := range terms {
		slug := catalog.CitySlug(word)
		if portals[slug] {
			preferred[slug] = true
			delete(terms, word) // The place alone is never a topic match.
		}
	}
	bySource := map[string][]sampleView{}
	for _, v := range views {
		if place != "" && v.place == place {
			bySource[v.source.ID] = append(bySource[v.source.ID], v)
		}
	}
	for i := range entries {
		s := &entries[i]
		m := SourceMatch{Reference: s.Reference, Capture: s.CaptureID}
		for _, measure := range s.Measures {
			if measure.Role == "measurement" && measure.ID == o.Measurement {
				m.Fields = append(m.Fields, measure.Field)
			}
		}
		title := catalog.Normalize(s.Title)
		topic := titleMatches(title, o.Measurement)
		subject := words(title)
		related := slices.ContainsFunc(families, subject.has)
		hits := 0
		for _, word := range strings.Fields(title) {
			if len([]rune(word)) >= 4 && terms[word] && !commonWords[word] && !hasPhrase(place, word) {
				hits++
			}
		}
		score := min(hits, 5)
		if hits > 0 {
			m.Evidence = append(m.Evidence, "title_terms")
		}
		if related {
			score += 6
			m.Evidence = append(m.Evidence, "related_topic")
			if terms.has("reading readings level levels mediciones mesures nivel niveles nivell nivells уровень уровни измерения") &&
				subject.has("data dades datos lectures readings mediciones mesures измерения") &&
				subject.has("monitoring monitoritzacio monitorizacion sensor sensors station stations estacions estaciones") {
				score += 4
				m.Evidence = append(m.Evidence, "monitoring_data")
			}
		}
		if topic {
			score += 12
			m.Evidence = append(m.Evidence, "topic")
		}
		if len(m.Fields) > 0 {
			score += 24
			m.Evidence = append(m.Evidence, "measurement")
			for _, v := range bySource[s.ID] {
				if v.hasMeasure(m.Fields) && (!isRentSeries(o.Measurement) || topic && candidateTitle(s, o.Measurement)) {
					m.Windows++
					ready = append(ready, v)
				}
			}
		}
		if score == 0 {
			continue
		}
		if preferred[s.Portal] && (topic || related || len(m.Fields) > 0) {
			score += 40
			m.Evidence = append(m.Evidence, "requested_portal")
		}
		if m.Windows > 0 {
			score += 100
			m.Evidence = append(m.Evidence, "saved_municipality")
		}
		if place != "" && hasPhrase(catalog.Normalize(s.Publisher+" "+s.Title), place) {
			score += 8
			m.Evidence = append(m.Evidence, "place_label")
		}
		results = append(results, ranked{m, score})
	}
	slices.SortFunc(results, func(x, y ranked) int { return cmp.Or(cmp.Compare(y.rank, x.rank), cmp.Compare(x.match.ID, y.match.ID)) })
	o.Total = len(results)
	for _, hit := range results[:min(10, len(results))] {
		o.Matches = append(o.Matches, hit.match)
	}
	return ready
}
