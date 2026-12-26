package timeline

import (
	"context"
	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/explore"
	"github.com/xyzzylabs/civic-data-mcp/internal/history"
	"github.com/xyzzylabs/civic-data-mcp/internal/press"
)

func (r *ranker) newspapers(ctx context.Context, root string) error {
	q := press.Request{Query: r.Query, From: r.From, Until: r.Until, Mode: r.Mode, OCR: r.OCR, Index: r.Index}
	// Full names are units. Otherwise an isolated article can outrank
	// the actual historical spelling and become the evidence excerpt.
	if r.focus.Kind != "" || len(strings.Fields(r.normalized)) == 1 {
		q.Mode = "phrase"
	}
	stats, err := press.VisitMatches(ctx, root, q, r.out.Alternatives, func(p press.Hit, raw, expr string, alternative int) error {
		rec := p.Receipt
		s := rec.Source
		e := Evidence{Expression: expr, Page: p.Page, Capture: rec.CaptureID, Engine: rec.Engine, TextHits: p.Hits, Approximate: p.ApproximateHits, PageSHA: p.PageSHA, SourceURL: s.SourceURL, SHA: s.SHA256, Access: s.AccessDate}
		if len(p.Excerpts) > 0 {
			x := p.Excerpts[0]
			for _, v := range p.Excerpts {
				if !v.Approximate {
					x = v
					break
				}
			}
			x.Text, x.Match = strings.Clone(x.Text), strings.Clone(x.Match)
			e.Excerpt = &x
		}
		text := press.ForEntities(raw)
		match := "all_words"
		switch {
		case alternative > 0:
			match = "variant"
		case p.ApproximateHits == p.Hits || (p.ApproximateHits > 0 && r.lexical("", []string{text}) == ""):
			// In all-word mode a single fuzzy term can be essential even
			// when other words in the same query have exact occurrences.
			match = "ocr"
			for _, v := range p.Excerpts {
				if v.Approximate {
					v.Text, v.Match = strings.Clone(v.Text), strings.Clone(v.Match)
					e.Excerpt = &v
					break
				}
			}
		case q.Mode == "phrase" || strings.Contains(" "+catalog.Normalize(text)+" ", " "+r.normalized+" "):
			match = "phrase"
		}
		es := r.resolver.Text(text)
		// Scans can carry a library stamp. The repository's own name at
		// an edge of a DDD scan is not evidence of contemporary activity.
		if strings.HasPrefix(s.SourceURL, "https://ddd.uab.cat/pub/") {
			for i, v := range es {
				if v.Kind == "organization" && catalog.Normalize(v.Text) == "universitat autonoma de barcelona" {
					body := strings.TrimSpace(text)
					if (strings.HasSuffix(body, v.Text) || strings.HasPrefix(body, v.Text)) && strings.Count(body, v.Text) == 1 {
						es[i].Role = "possible_repository_mark"
					}
				}
			}
		}
		date := history.Date{Text: s.IssueDate, Field: "issue_date", Start: s.IssueDate, End: s.IssueDate, Precision: "day", Role: "issue_date"}
		url := s.RecordURL
		if url == "" {
			url = s.SourceURL
		}
		return r.add(Row{ID: id(newspaper, s.Newspaper, s.IssueDate, s.Edition, strconv.Itoa(p.Page)), Type: "page", Source: newspaper, Title: s.Newspaper, URL: url, Match: match, Evidence: e, Dates: []history.Date{date}, Mentions: es}, nil)
	})
	c := &r.out.Coverage
	c.Captures, c.Pages, c.Index, c.Stale = stats.Captures, stats.Pages, stats.IndexID, stats.Stale
	return err
}

func (r *ranker) archives(ctx context.Context, root string) error {
	visit := func(a archives.Archive, p archives.Receipt, i archives.Item) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		r.out.Coverage.ArchiveRecords++
		h, err := r.resolver.Description(i)
		if err != nil {
			return err
		}
		e := Evidence{Capture: p.CaptureID, SHA: p.SHA256, SourceURL: p.URL, Access: p.AccessDate, Record: &history.Record{Archive: a.ID, Capture: p.CaptureID, Identifier: i.ID}}
		fields := []string{}
		for _, values := range [][]string{i.Titles, i.Creators, i.Publishers, i.Subjects, i.Coverage, i.Dates} {
			fields = append(fields, values...)
		}
		title := h.Title
		if title == "" {
			title = i.ID
		}
		return r.add(Row{ID: id(archive, a.Endpoint, i.ID), Source: archive, Type: "description", Title: title, URL: h.URL, Evidence: e, Dates: h.Dates, Mentions: h.Entities}, fields)
	}
	if err := archives.VisitDescriptions(ctx, root, "", "", "", visit); err != nil {
		return err
	}
	return archiveimage.VisitDescriptions(ctx, root, visit)
}

func datasetPeriod(v explore.Hit) []history.Date {
	if t, err := time.Parse("2006-01", v.Month); err == nil && t.Year() > 0 {
		return []history.Date{{Field: "month", Role: "edition", Text: v.Month, Precision: "month", Start: v.Month + "-01", End: t.AddDate(0, 1, -1).Format(time.DateOnly)}}
	}
	if t, err := time.Parse("2006", v.Year); err == nil && t.Year() > 0 {
		return []history.Date{{Field: "edition_year", Role: "edition", Text: v.Year, Precision: "year", Start: v.Year + "-01-01", End: v.Year + "-12-31"}}
	}
	return nil
}

func (r *ranker) cell(v history.Link, d *history.Date, e Evidence) error {
	typ, role := "register", "registered_name"
	var ds []history.Date
	if v.Capture != "" {
		typ, role = "portal_cell", "name_cell"
		if v.Basis == "holding_institution_name" {
			role = "holding_institution"
		}
	}
	if d != nil {
		ds = []history.Date{*d}
	}
	e.Cell, e.Capture, e.Dataset = &v, v.Capture, v.Dataset
	entity := history.Entity{Field: v.Column, Code: v.Code, Name: v.Name, Text: v.Value, Role: role, Basis: v.Basis, Kind: v.Kind}
	key := id(data, typ, v.Dataset, v.Capture, strconv.Itoa(v.Row), v.Column)
	return r.add(Row{ID: key, Source: data, Type: typ, Title: v.Name, URL: e.SourceURL, Dates: ds, Mentions: []history.Entity{entity}, Evidence: e}, []string{v.Value, v.Name, v.Code})
}

func (r *ranker) datasets(ctx context.Context, root string) error {
	c := &r.out.Coverage
	err := r.resolver.RegisterRows(func(ref history.Reference, l history.Link) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.RegisterRows++
		if r.From != "" || r.Until != "" {
			return nil
		}
		return r.cell(l, nil, Evidence{SHA: ref.SHA, SourceURL: ref.URL, Access: ref.Access})
	})
	if err != nil {
		return err
	}
	ids := r.Modern
	if len(ids) == 0 {
		ids, c.NeedsSelection, err = history.DiscoverOpenRows(root)
		if err != nil {
			return err
		}
	}
	if len(ids) > 0 {
		var cells []history.OpenRow
		c.Modern, err = history.VisitOpenRows(ctx, root, ids, func(cell history.OpenRow) error { cells = append(cells, cell); return nil })
		if err != nil {
			return err
		}
		c.Cells = len(cells)
		targets := map[string]Evidence{}
		for _, t := range c.Modern {
			// A portal sample can depend on several publisher responses. All
			// of their receipts remain available in coverage.modern_pages.
			e := Evidence{Portal: t.Portal}
			if len(t.Sources) == 1 {
				src := t.Sources[0]
				e.SourceURL, e.SHA, e.Access = src.URL, src.SHA256, src.AccessDate
			}
			targets[t.Capture] = e
		}
		for _, cell := range cells {
			if err := r.cell(cell.Link, cell.Date, targets[cell.Link.Capture]); err != nil {
				return err
			}
		}
	}
	metadata, err := explore.VisitSavedData(ctx, root, r.CatalogID, func(v explore.Hit) error {
		c.Metadata++
		fields := []string{v.Title, v.Publisher, v.DatasetID}
		if r.focus.Kind == "" && r.lexical(v.Title, fields) == "" {
			return nil
		}
		es, ds := r.resolver.Metadata(v.Title, v.Publisher)
		ds = append(ds, datasetPeriod(v)...)
		e := Evidence{Portal: v.Portal, Dataset: v.DatasetID, Status: v.Status, Table: v.TableID, Snapshot: v.SnapshotID, Capture: v.CaptureID, SourceURL: v.URL, Access: v.AccessDate}
		key := id(data, v.Origin, v.Portal, v.DatasetID, v.TableID, v.SnapshotID, v.ResourceID)
		return r.add(Row{ID: key, Source: data, Type: v.Origin, Title: v.Title, URL: v.URL, Dates: ds, Mentions: es, Evidence: e}, fields)
	})
	if err != nil {
		return err
	}
	c.CatalogID, c.Problems = metadata.CatalogID, metadata.Problems
	return nil
}
