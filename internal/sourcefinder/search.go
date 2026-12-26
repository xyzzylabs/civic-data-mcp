package sourcefinder

import (
	"context"
	"errors"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type discover func(context.Context, string, archiveimage.Search) (archiveimage.Page, error)
type session struct {
	pages      []archiveimage.Page
	fetch      discover
	cache      map[string]archiveimage.Page
	live       map[string]bool
	hits       [4]map[string]bool
	attempted  map[string]Attempt
	stopped    map[string]string
	requests   int
	incomplete bool
}

func (q OnlineRequest) route(n Need, a string) archiveimage.Search {
	r := archiveimage.Search{Archive: a, Query: n.Query, Place: n.Place, Limit: q.Limit}
	if a == "icgc" {
		r.Collection = q.Collection
	} else if a == "mdc" {
		r.Collection = q.MDCCollection
	}
	return r
}

func preview(ctx context.Context, r archiveimage.Search) (archiveimage.Page, error) {
	r.DryRun = true
	return archiveimage.Discover(ctx, "", r)
}

func newSession(pages []archiveimage.Page, fetch discover) *session {
	s := &session{pages: pages, fetch: fetch, cache: map[string]archiveimage.Page{}, live: map[string]bool{}, attempted: map[string]Attempt{}, stopped: map[string]string{}}
	for _, p := range pages {
		if p.Image != nil {
			continue
		}
		prev, ok := s.cache[p.MetadataURL]
		if !ok || prev.AccessDate < p.AccessDate || prev.AccessDate == p.AccessDate && prev.ID > p.ID {
			s.cache[p.MetadataURL] = p
		}
	}
	return s
}
func (s *session) locations() locations { return locations{archiveimage.Conflicts(s.pages), s.live} }

func (s *session) request(ctx context.Context, root string, q OnlineRequest, r archiveimage.Search) (archiveimage.Page, Attempt, error) {
	plan, err := preview(ctx, r)
	if err != nil {
		return archiveimage.Page{}, Attempt{}, err
	}
	u := plan.MetadataURL
	a := Attempt{Archive: r.Archive, URL: u}
	cached, found := s.cache[u]
	if prev, ok := s.attempted[u]; ok {
		if prev.Error != "" {
			return archiveimage.Page{}, prev, nil
		}
		a.Status = "reused"
	} else if found && !q.Refresh {
		a.Status = "cached"
	} else if q.DryRun {
		a.Status = "planned"
		return archiveimage.Page{}, a, nil
	} else if code := s.stopped[r.Archive]; code != "" {
		a.Status, a.Error = "skipped", code
		return archiveimage.Page{}, a, nil
	} else {
		s.requests++
		p, err := s.fetch(ctx, root, r)
		if err != nil {
			if ctx.Err() != nil {
				return archiveimage.Page{}, a, ctx.Err()
			}
			var e *snapshot.Error
			if !errors.As(err, &e) {
				return archiveimage.Page{}, a, err
			}
			switch e.Code {
			case "fetch_failed", "rate_limited", "fetch_timeout", "not_found", "invalid_archive", "invalid_request", "budget_exceeded":
				s.incomplete = true
				if errors.Is(err, archiveimage.ErrCommonsBusy) {
					a.Status, a.Error = "failed", "publisher_busy"
					s.attempted[u] = a
					s.stopped[r.Archive] = a.Error
					return archiveimage.Page{}, a, nil
				}
				a.Status, a.Error = "failed", e.Code
				if e.Code == "rate_limited" || e.Code == "fetch_timeout" || e.Code == "fetch_failed" {
					s.stopped[r.Archive] = e.Code
				}
				s.attempted[u] = a
				return archiveimage.Page{}, a, nil
			default:
				return archiveimage.Page{}, a, err
			}
		}
		if p.MetadataURL != u || p.Archive != r.Archive || p.Image != nil || p.ID == "" {
			return archiveimage.Page{}, a, &snapshot.Error{Code: "invalid_capture", Message: "metadata route mismatch"}
		}
		a.Status = "fetched"
		s.live[p.ID] = true
		s.cache[u], cached = p, p
		if !containsID(s.pages, p.ID) {
			s.pages = append(s.pages, p)
		}
	}
	a.Count, a.ID = len(cached.Rows), cached.ID
	s.attempted[u] = a
	return cached, a, nil
}

func containsID(pages []archiveimage.Page, id string) bool {
	for _, p := range pages {
		if p.ID == id {
			return true
		}
	}
	return false
}

// A detail request may only target an identifier returned by this search.
// No URL from the result is ever followed. The publisher adapter reconstructs it.
func (s *session) search(ctx context.Context, root string, q OnlineRequest, n Need, i int, steps *[]Attempt) error {
	s.hits[i] = map[string]bool{}
	for _, a := range q.Publishers {
		p, attempt, err := s.request(ctx, root, q, q.route(n, a))
		if err != nil {
			return err
		}
		*steps = append(*steps, attempt)
		for _, r := range p.Rows {
			s.hits[i][identity(a, r.Identifier)] = true
		}
		if a != "icgc" || len(p.Rows) == 0 {
			continue
		}
		chosen := p.Rows[0]
		best := -1
		for _, r := range p.Rows {
			score := relevance[lexical(n, r.Title, r.Place, r.WorkDate, r.Author)]
			if n.Archive == a && r.Identifier == n.Identifier {
				score = relevance["identity"]
			}
			if score > best {
				chosen, best = r, score
			}
		}
		_, detail, err := s.request(ctx, root, q, archiveimage.Search{Archive: a, Identifier: chosen.Identifier})
		if err != nil {
			return err
		}
		*steps = append(*steps, detail)
	}
	return nil
}

const searchBudget = 120 * time.Second
