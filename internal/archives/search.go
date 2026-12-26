package archives

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func captures(root, id string) ([]string, error) {
	if id != "" {
		if !snapshot.DigestPattern.MatchString(id) {
			return nil, invalid("expected archive capture ID")
		}
		return []string{id}, nil
	}
	dir := filepath.Join(root, folder)
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !st.IsDir() {
		return nil, fail("store_error", "expected private archive directory")
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, fail("store_error", "cannot open archive directory")
	}
	defer f.Close()
	names, err := f.ReadDir(129)
	if err != nil && err != io.EOF {
		return nil, fail("store_error", "cannot enumerate archive pages")
	}
	if len(names) > 128 {
		return nil, fail("budget_exceeded", "pin one archive capture above 128 directory entries")
	}
	var ids []string
	for _, entry := range names {
		if strings.HasPrefix(entry.Name(), ".pending-") {
			continue
		}
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !snapshot.DigestPattern.MatchString(name) {
			return nil, fail("store_error", "unexpected archive entry")
		}
		ids = append(ids, name)
	}
	slices.Sort(ids)
	return ids, nil
}

// Only bare years and ISO days. In particular a timestamp from a digital
// accession is not a year for the described work.
func (i Item) hasYear(year string) bool {
	for _, v := range i.Dates {
		if v == year || len(v) == 10 && strings.HasPrefix(v, year+"-") && day(v) {
			return true
		}
	}
	return false
}
func (i Item) matches(q Search, terms []string) bool {
	if q.Identifier != "" && q.Identifier != i.ID || q.Year != "" && !i.hasYear(q.Year) {
		return false
	}
	if q.Set != "" && !(q.Kind == "sets" && i.ID == q.Set) && !slices.Contains(i.Sets, q.Set) {
		return false
	}
	if len(terms) == 0 {
		return true
	}
	fields := slices.Concat([]string{i.ID}, i.Titles, i.Creators, i.Subjects, i.Coverage, i.Publishers)
	text := " " + catalog.Normalize(strings.Join(fields, " ")) + " "
	for _, w := range terms {
		if !strings.Contains(text, " "+w+" ") {
			return false
		}
	}
	return true
}
func search(ctx context.Context, root string, q Search) (Results, error) {
	out := Results{Receipts: []Receipt{}, Rows: []Item{}, Note: notice + " Counts are observations, including repeated captures. Use distinct_identifiers for unique provider identifiers. Header-only rows have no item metadata. Deletions describe one edition only."}
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Kind == "" {
		q.Kind = "records"
	}
	terms := strings.Fields(catalog.Normalize(q.Query))
	_, known := lookup(q.Archive)
	if q.Archive != "" && !known || q.Kind != "sets" && q.Kind != "records" || q.Year != "" && (!yearRE.MatchString(q.Year) || q.Kind != "records") || q.Query != "" && len(terms) == 0 || q.Offset < 0 || q.Limit < 1 || q.Limit > 20 || q.Set != "" && !spec.MatchString(q.Set) {
		return Results{}, invalid("invalid archive search filters")
	}
	distinct := map[[2]string]bool{}
	err := walk(ctx, root, q, func(d decoded) error {
		a, _ := lookup(d.rec.Archive)
		out.Receipts = append(out.Receipts, d.rec)
		for _, item := range d.items {
			if !item.matches(q, terms) {
				continue
			}
			if out.Total >= q.Offset && len(out.Rows) < q.Limit {
				out.Rows = append(out.Rows, item.display())
			}
			out.Total++
			distinct[[2]string{a.Endpoint, item.ID}] = true
		}
		return nil
	})
	if err != nil {
		return Results{}, err
	}
	if end := q.Offset + len(out.Rows); end < out.Total {
		out.Next = &end
	}
	out.Distinct = len(distinct)
	if b, err := json.Marshal(out); err != nil || len(b) > 512<<10 {
		return Results{}, fail("budget_exceeded", "reduce limit or pin one archive capture")
	}
	return out, nil
}

// walk verifies the same envelopes for detailed and cross-catalog search.
func walk(ctx context.Context, root string, q Search, fn func(decoded) error) error {
	ids, err := captures(root, q.Capture)
	if err != nil {
		return err
	}
	budget := int64(maxScan)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, d, err := load(root, id, &budget)
		if err != nil {
			return err
		}
		if q.Archive != "" && q.Archive != d.rec.Archive || d.rec.Kind != q.Kind {
			if q.Capture != "" {
				return invalid("capture does not match the archive or kind")
			}
			continue
		}

		if err := fn(d); err != nil {
			return err
		}
	}
	return nil
}

// VisitRecords scans one verified page at a time. Collection inventories,
// tombstones and identifier-only listings are not descriptive records.
func VisitRecords(ctx context.Context, root, archiveID, captureID, year string, visit func(Archive, Receipt, Item, string) error) error {
	return VisitDescriptions(ctx, root, archiveID, captureID, year, func(a Archive, r Receipt, i Item) error {
		// Include the complete sanitized fields. Only the displayed item is shortened.
		fields := slices.Concat(i.Titles, i.Creators, i.Subjects, i.Coverage, i.Publishers, i.Types, i.Dates)
		return visit(a, r, i.display(), strings.Join(fields, " "))
	})
}

// VisitDescriptions passes all sanitized metadata before display truncation.
// The same archive budgets, validation and exclusions apply to both visitors.
func VisitDescriptions(ctx context.Context, root, archiveID, captureID, year string, visit func(Archive, Receipt, Item) error) error {
	if _, ok := lookup(archiveID); archiveID != "" && !ok {
		return invalid("unknown archive")
	}
	if year != "" && !yearRE.MatchString(year) {
		return invalid("expected four-digit archive_year")
	}
	q := Search{Kind: "records", Archive: archiveID, Capture: captureID, Year: year}
	return walk(ctx, root, q, func(d decoded) error {
		a, _ := lookup(d.rec.Archive)
		for _, i := range d.items {
			if i.HeaderOnly || i.Deleted || !i.matches(q, nil) {
				continue
			}
			if err := visit(a, d.rec, i); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
}
