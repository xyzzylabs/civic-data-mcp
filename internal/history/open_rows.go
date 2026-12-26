package history

import (
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// OpenRow is one verified public cell. Date describes the source record,
// never an assertion of the institution's existence or the date of custody.
type OpenRow struct {
	Link Link
	Date *Date
}

// DiscoverOpenRows lists only capture IDs. Never choose an arbitrary subset
// when more than four pages exist. VisitOpenRows verifies the selected bytes.
func DiscoverOpenRows(root string) (ids []string, needsSelection bool, err error) {
	dir := filepath.Join(root, "portal-pages")
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	bad := failure("store_error", "cannot inspect private portal pages")
	if err != nil || !st.IsDir() {
		return nil, false, bad
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil, false, bad
	}
	defer d.Close()
	if opened, err := d.Stat(); err != nil || !os.SameFile(st, opened) {
		return nil, false, bad
	}
	// Bound work even in a directory full of unrelated or pending files.
	names, err := d.Readdirnames(4097)
	if err != nil && err != io.EOF {
		return nil, false, bad
	}
	if len(names) > 4096 {
		return nil, true, nil
	}
	for _, name := range names {
		id, ok := strings.CutSuffix(name, ".json")
		if ok && snapshot.DigestPattern.MatchString(id) {
			ids = append(ids, id)
			if len(ids) > 4 {
				return nil, true, nil
			}
		}
	}
	slices.Sort(ids)
	return ids, false, nil
}

func openRowDate(page portals.Result, row map[string]any) *Date {
	switch {
	case page.Portal == "generalitat" && page.Request.DatasetID == "t3s8-kna9":
		// The catalog covers publications of 1931–1939. An indexed search
		// year, if supplied, must agree with the publication's Any field.
		y, ok := row["any"].(string)
		if !ok || !yearOnly.MatchString(y) || y < "1931" || y > "1939" {
			return nil
		}
		if searchYear, ok := row["any_cercador"]; ok && searchYear != y {
			return nil
		}
		return &Date{Field: "any", Text: y, Start: y + "-01-01", End: y + "-12-31", Precision: "year", Role: "publication_year"}
	case page.Portal == "aoc" && page.Request.DatasetID == "769d7434-8a6b-4df8-8881-64ac278572a1" && page.Request.ResourceID == "60308845-bcba-4f74-ae1f-bf10f171b8bd":
		// This specific resource lists 2021 invitations. Keep calendar
		// precision even though the source serializes the day as midnight.
		s, _ := row["DATA"].(string)
		date, ok := strings.CutSuffix(s, "T00:00:00")
		if !ok || !strings.HasPrefix(date, "2021-") {
			return nil
		}
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return nil
		}
		return &Date{Field: "DATA", Text: s, Start: date, End: date, Precision: "day", Role: "invitation_date"}
	}
	return nil
}

// An allowlisted column is insufficient on its own. For instance, an
// ORGANISME field may also contain an individual's name. Accept only full
// institutional labels in the reviewed vocabulary or a complete place key.
func (t *targets) openLink(x *entityIndex, roads *streetIndex, cell Link) (Link, bool) {
	v := cell.Value
	if strings.ContainsAny(v, ";|<>@/\\&:") || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return Link{}, false
	}
	key := catalog.Normalize(v)
	switch cell.Kind {
	case "organization":
		words := entityTokenize(v)
		if len(words.keys) == 0 || x.organization(words, 0, false) != len(words.keys) {
			return Link{}, false
		}
		cell.Name = v
	case "municipality":
		if cell.Basis == "ine_code" {
			if city, ok := t.cities[v]; ok {
				cell.Name, cell.Code = city.name, city.code
			} else if len(t.cities) == 0 {
				// Built-in city labels remain available without the optional export.
				for _, m := range reviewedMunicipalities {
					if m.Code == v {
						cell.Name, cell.Code = m.Name, m.Code
						break
					}
				}
			}
			if cell.Code == "" {
				return Link{}, false
			}
		} else {
			city := x.places[key]
			if city.Code == "" {
				return Link{}, false
			}
			cell.Name, cell.Code = city.Name, city.Code
		}
	case "street":
		e := roads.names[key]
		if e.Code == "" || e.Basis == "ambiguous" {
			return Link{}, false
		}
		cell.Name, cell.Code = e.Name, e.Code
	default:
		return Link{}, false
	}
	return cell, true
}

// VisitOpenRows replays each saved page, then emits only matching cells,
// in capture, one-based row and column order. Other source fields stay private.
func VisitOpenRows(ctx context.Context, root string, ids []string, visit func(OpenRow) error) ([]Target, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		var err error
		ids, _, err = DiscoverOpenRows(root)
		if err != nil || len(ids) == 0 {
			return nil, err
		}
	}
	if len(ids) > 4 {
		return nil, invalid("at most four portal pages")
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	for i, id := range ids {
		if !snapshot.DigestPattern.MatchString(id) || i > 0 && id == ids[i-1] {
			return nil, invalid("expected distinct modern portal capture IDs")
		}
	}
	t, err := loadTargets(ctx, root, nil)
	if err != nil {
		return nil, err
	}
	var rows []OpenRow
	roads, err := newStreetIndex(t.streets)
	if err != nil {
		return nil, err
	}
	x := newEntityIndex(t.places)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := portals.Replay(ctx, root, portals.Lookup{ID: id})
		if err != nil {
			return nil, err
		}
		if len(page.Rows) == 0 {
			t.pages = append(t.pages, Target{Capture: page.CaptureID, Dataset: page.Request.DatasetID, Portal: page.Portal, Sources: page.Sources, Columns: []string{}})
			continue
		}
		if err := t.indexPage(page); err != nil {
			return nil, err
		}
		for _, links := range t.cells {
			for _, l := range links {
				if cell, ok := t.openLink(x, roads, l); ok {
					rows = append(rows, OpenRow{Link: cell, Date: openRowDate(page, page.Rows[cell.Row-1])})
				}
			}
		}
		clear(t.cells)
	}
	slices.SortFunc(rows, func(a, b OpenRow) int {
		return cmp.Or(strings.Compare(a.Link.Capture, b.Link.Capture), cmp.Compare(a.Link.Row, b.Link.Row), strings.Compare(a.Link.Column, b.Link.Column))
	})
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := visit(row); err != nil {
			return nil, err
		}
	}
	return t.pages, nil
}
