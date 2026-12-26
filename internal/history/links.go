package history

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// One-based row numbers are relative to the indicated export or capture.
// Return only the matching cell. Never project unrelated columns.
type Link struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Basis   string `json:"basis"`
	Dataset string `json:"dataset_id"`
	Capture string `json:"capture_id,omitempty"`
	Row     int    `json:"row"`
	Column  string `json:"column"`
	Value   string `json:"value"`
	Code    string `json:"code,omitempty"`
}
type Target struct {
	Capture string           `json:"capture_id"`
	Portal  string           `json:"portal"`
	Dataset string           `json:"dataset_id"`
	Sources []portals.Source `json:"sources"`
	Rows    int              `json:"rows"`
	Columns []string         `json:"eligible_columns"`
}
type targets struct {
	registers
	pages []Target
	cells map[[2]string][]Link
}

func targetField(portal, dataset, column string) (kind, basis string) {
	// This catalog labels the institution holding a physical copy. Never
	// split multi-institution cells or apply its field semantics to other tables.
	if portal == "generalitat" && dataset == "t3s8-kna9" && column == "exemplar_f_sic" {
		return "organization", "holding_institution_name"
	}
	switch catalog.Normalize(column) {
	case "nom ens", "nom ens que el forma", "nom organisme", "organisme", "nom organ", "organisme contractant", "organisme editor", "nom entitat", "institucio entitat", "nom institucio", "nombre organismo", "nombre entidad", "organization name", "organisation name":
		return "organization", "name_match"
	case "municipi", "nom municipi", "municipio", "nombre municipio", "municipality":
		return "municipality", "name_match"
	case "codi municipi ine", "codigo ine municipio", "codigo municipio ine":
		return "municipality", "ine_code"
	case "nom via", "nom carrer", "nombre via", "street name":
		return "street", "name_match"
	}
	return "", ""
}
func (t *targets) indexPage(page portals.Result) error {
	if page.Request.DatasetID == "" || len(page.Sources) == 0 || len(page.Rows) == 0 {
		return invalid("expected a replayable portal page with data rows")
	}
	info := Target{Capture: page.CaptureID, Dataset: page.Request.DatasetID, Portal: page.Portal, Sources: page.Sources, Rows: len(page.Rows), Columns: []string{}}
	cols := map[string]bool{}
	for i, row := range page.Rows {
		for _, col := range slices.Sorted(maps.Keys(row)) {
			kind, basis := targetField(info.Portal, info.Dataset, col)
			if kind == "" {
				continue
			}
			cols[col] = true
			v, ok := row[col].(string)
			if !ok || len(v) > 512 {
				continue
			}
			key := catalog.Normalize(v)
			if basis == "ine_code" {
				if len(v) != 5 || strings.Trim(v, "0123456789") != "" {
					continue
				}
				key = "ine:" + v
			}
			if key == "" {
				continue
			}
			k := [2]string{kind, key}
			cell := Link{Kind: kind, Basis: basis, Dataset: info.Dataset, Capture: info.Capture, Row: i + 1, Column: col, Value: v}
			t.cells[k] = append(t.cells[k], cell)
		}
	}
	info.Columns = slices.Sorted(maps.Keys(cols))
	t.pages = append(t.pages, info)
	return nil
}
func loadTargets(ctx context.Context, root string, ids []string) (targets, error) {
	t := targets{cells: map[[2]string][]Link{}}
	if len(ids) > 4 {
		return t, invalid("at most four portal pages")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !snapshot.DigestPattern.MatchString(id) || seen[id] {
			return t, invalid("expected distinct modern portal capture IDs")
		}
		seen[id] = true
	}
	var err error
	if t.registers, err = loadReferences(root); err != nil {
		return t, err
	}
	for _, id := range ids {
		page, err := portals.Replay(ctx, root, portals.Lookup{ID: id})
		if err != nil {
			return t, err
		}
		if err := t.indexPage(page); err != nil {
			return t, err
		}
	}
	return t, nil
}

func (t *targets) links(entities, variants []Entity) ([]Link, int) {
	var out []Link
	seen := map[[2]string]bool{}
	total := 0
	appendLink := func(l Link) {
		total++
		if len(out) < 40 {
			out = append(out, l)
		}
	}
	for _, e := range entities {
		key := [2]string{e.Kind, catalog.Normalize(e.Name)}
		if seen[key] || e.Basis == "ambiguous" {
			continue
		}
		seen[key] = true
		var r registerRow
		var dataset, col, basis string
		switch e.Kind {
		case "street":
			r, dataset, col, basis = t.streets[e.Code], streetsID, "codi_via", "barcelona_street_code"
		case "municipality":
			r, dataset, col, basis = t.cities[e.Code], centresID, "codi_municipi_ine", "ine_code"
		}
		if r.row > 0 && r.name == e.Name {
			appendLink(Link{Kind: e.Kind, Name: e.Name, Code: e.Code, Basis: basis, Dataset: dataset, Row: r.row, Column: col, Value: e.Code})
		}
		keys := [][2]string{key}
		if e.Kind == "municipality" && e.Code != "" {
			keys = append(keys, [2]string{e.Kind, "ine:" + e.Code})
		}
		for _, k := range keys {
			for _, cell := range t.cells[k] {
				cell.Name = e.Name
				appendLink(cell)
			}
		}
	}
	// Only reviewed direct variants can bridge different institution names.
	// Retain this weaker basis separately from a literal name match.
	for _, e := range variants {
		if e.Kind != "organization" {
			continue
		}
		key := [2]string{e.Kind, catalog.Normalize(e.Name)}
		if seen[key] {
			continue
		}
		seen[key] = true
		for _, cell := range t.cells[key] {
			cell.Name = e.Text
			cell.Basis = "reviewed_variant"
			appendLink(cell)
		}
	}
	return out, total - len(out)
}
