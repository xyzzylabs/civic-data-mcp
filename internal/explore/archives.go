package explore

import (
	"context"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
)

func (e engine) archiveReader() bool {
	return e.cfg == nil || e.cfg.Profile != inventory.UniversalProfile || slices.Contains(e.cfg.Tools, "search_archive")
}
func (e engine) checkArchiveScope(q *SearchRequest) error {
	if q.Archive != "" || q.ArchiveYear != "" || q.ArchiveCapture != "" {
		if q.Origin != "" && q.Origin != "archive" {
			return invalid("archive filters require archive origin")
		}
		q.Origin = "archive"
	}
	if q.Origin == "archive" {
		if q.ExcludeArchives || q.Month != "" || q.Year != "" || q.City != "" || len(q.LivePortals) > 0 || q.DirectoryID != "" || q.CatalogID != "" {
			return invalid("use archive_year for literal archive dates and query for place names. Omit data-only filters")
		}
		if !e.archiveReader() {
			return fail("archive_unavailable", "load the archives provider for this store")
		}
	}
	return nil
}
func (e engine) useArchives(q SearchRequest) bool {
	return !q.ExcludeArchives && (q.Origin == "" || q.Origin == "archive") && q.Month == "" && q.Year == "" && q.City == "" && e.archiveReader()
}

// Search all matching descriptions before grouping, so a change of title
// cannot suppress a match in an older observation. Never collapse by title.
func (idx *index) addArchives(ctx context.Context, root string, q SearchRequest, text string, words []string) error {
	seen := map[[2]string]int{}
	return archives.VisitRecords(ctx, root, q.Archive, q.ArchiveCapture, q.ArchiveYear, func(a archives.Archive, p archives.Receipt, i archives.Item, fields string) error {
		title := i.ID
		if len(i.Titles) > 0 {
			title = i.Titles[0]
		}
		h := Hit{Origin: "archive", Status: "metadata_only", Portal: i.Archive, DatasetID: i.ID, Title: title, URL: i.Link, AccessDate: p.AccessDate,
			Record: &ArchiveRecord{i.Archive, p.CaptureID, i.ID}, ArchiveSHA256: p.SHA256, ArchiveDates: i.Dates, ArchiveViews: []string{i.Archive}, Observations: 1}
		if len(i.Publishers) > 0 {
			h.Publisher = i.Publishers[0]
		}
		var tmp index
		tmp.add(h, nil, a.Name, fields)
		row := tmp.rows[0]
		if !q.matches(row.Hit) || !score(&row, words, text, false) {
			return nil
		}
		row.terms = ""
		key := [2]string{a.Endpoint, i.ID}
		pos, exists := seen[key]
		if !exists {
			seen[key] = len(idx.rows)
			idx.rows = append(idx.rows, row)
			return nil
		}
		prev := &idx.rows[pos]
		views := prev.ArchiveViews
		if !slices.Contains(views, a.ID) {
			views = append(views, a.ID)
			slices.Sort(views)
		}
		count := prev.Observations + 1
		if row.score > prev.score || row.score == prev.score && row.AccessDate > prev.AccessDate {
			*prev = row
		}
		prev.Observations = count
		prev.ArchiveViews = views
		return nil
	})
}

// Preserve exact hits first. Then alternate the two ranked lists to keep a
// long sequence of editions from hiding all records from the other domain.
// Run once before slicing so offset and limit never change the order.
func (idx *index) interleave() {
	start := 0
	for start < len(idx.rows) && idx.rows[start].score >= 1000 {
		start++
	}
	rows := idx.rows[start:]
	var groups [2][]record
	for _, r := range rows {
		g := 0
		if r.Origin == "archive" {
			g = 1
		}
		groups[g] = append(groups[g], r)
	}
	if len(groups[0]) == 0 || len(groups[1]) == 0 {
		return
	}
	g := 0
	if rows[0].Origin == "archive" {
		g = 1
	}
	for j := range rows {
		if len(groups[g]) == 0 {
			g = 1 - g
		}
		rows[j] = groups[g][0]
		groups[g] = groups[g][1:]
		g = 1 - g
	}
}
