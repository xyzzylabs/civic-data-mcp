package indicators

import (
	"context"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// Acquisition is narrower than search. Only follow a directional link from
// an identified municipality to a reviewed aggregate in the same inventory.
// A title hit, a place in a regional preview or a user-supplied ID is not a link.
func municipalLabel(s *SemanticSource) string {
	if s.indexed == nil || sampleMode(s) != "ckan_datastore" || s.Availability != "sampled" || s.PublisherField == "conflict" {
		return ""
	}
	for _, prefix := range []string{"Ajuntament de ", "Ajuntament d'", "Ajuntament d’", "Ayuntamiento de ", "Mairie de "} {
		if name, ok := strings.CutPrefix(s.Publisher, prefix); ok {
			return placeKey(name)
		}
	}
	return ""
}

func linkedPair(entries []SemanticSource, place, measure string) ([]*SemanticSource, string) {
	var copies, originals []*SemanticSource
	for i := range entries {
		s := &entries[i]
		if s.indexed == nil || s.Availability != "sampled" || s.Publisher == "" || s.PublisherField == "conflict" ||
			!candidateTitle(s, measure) || !slices.ContainsFunc(s.Measures, func(m Measure) bool { return m.ID == measure && m.Role == "measurement" }) {
			continue
		}
		if place != "" && municipalLabel(s) == place {
			copies = append(copies, s)
		}
		if sampleMode(s) == "socrata" || sampleMode(s) == "ods_records" || sampleMode(s) == "ckan_datastore" && municipalLabel(s) != place {
			originals = append(originals, s)
		}
	}
	if len(copies) > 1 {
		return nil, "ambiguous_municipal_sources"
	}
	if len(copies) == 0 {
		return nil, "no_reviewed_pair"
	}
	left := copies[0]
	a := indexDoc(*left)
	var pair []*SemanticSource
	for _, right := range originals {
		b := indexDoc(*right)
		if !a.references(b) {
			continue
		}
		d := matchDocs(a, b)
		f := freshness(a, b, d)
		if f == nil || f.Downstream != "left" || f.Reason != "" && f.Reason != "overlapping_clock_ranges" ||
			d.Status == "conflicting_hints" || left.Date == "" || left.Date != right.Date {
			return nil, "unverified_resource_link"
		}
		if pair != nil {
			return nil, "ambiguous_upstream"
		}
		pair = []*SemanticSource{left, right}
	}
	if pair == nil {
		return nil, "no_reviewed_pair"
	}
	return pair, ""
}

func projectionKeys(measure string) ([]string, int) {
	switch {
	case measure == "consumption":
		return []string{"any", "cdmun", "municipi", "codi sector", "descripcio sector", "consum kwh", "observacions"}, 120
	case measure == "reported_incidents":
		return []string{"municipi", "any", "mes", "tipus", "incidents"}, 500
	case measure == "dwellings":
		return []string{"codi territorial", "nom territori", "any", "periode", "habitatges", "renda"}, 500
	case isWasteMeasure(measure):
		return []string{"any", "codi municipi", "municipi", "kg hab any", "kg hab dia", "kg hab any recollida selectiva"}, 120
	}
	return nil, 0
}

// CKAN returns entire records. Accept only the reviewed aggregate headings
// including unprojected columns, even when the requested measurement exists.
func aggregateExtra(key string, waste bool) bool {
	switch key {
	case "id", "comarca", "provincia", "ambit territorial", "tram preus":
		return true
	}
	if waste {
		switch key {
		case "altres recollides selectives", "autocompostatge", "envasos lleugers", "f r r m", "f r r m percent", "ferralla",
			"generacio residus municipal", "generacio residus municipal totals", "materia organica", "medicaments", "olis vegetals",
			"paper i cartro", "piles", "poblacio", "poda i jardineria", "r s r m total", "r s r m percent total", "raee", "res especials en petites",
			"residus en petites quantitats rpq", "residus voluminosos fusta", "resta a diposit", "resta a incineracio",
			"resta a tractament mecanic", "resta a tractament mecanic biologic", "resta sense desglossar", "runes",
			"suma fraccio resta", "textil", "total recollida selectiva", "vidre":
			return true
		}
	}
	return false
}

func acquisitionProjection(s *SemanticSource, measure string, fields []portals.Field) (portals.ExpansionPage, string) {
	if isRentSeries(measure) && !candidateTitle(s, measure) {
		return portals.ExpansionPage{}, "unverified_geography"
	}
	if a, ok := aggregates[measure]; ok {
		return a.project(s, fields)
	}
	keys, limit := projectionKeys(measure)
	if limit == 0 {
		return inferredProjection(s, measure, fields)
	}
	cols := make([]string, len(keys))
	for _, f := range fields {
		if ambiguousElectricity(s, measure, f.Name) {
			return portals.ExpansionPage{}, "ambiguous_number_format"
		}
		key := fieldKey(f.Name)
		i := slices.Index(keys, key)
		if i < 0 {
			if qualityField(f.Name) || (s.Portal == "aoc" || sampleMode(s) == "ckan_datastore") && !aggregateExtra(key, isWasteMeasure(measure)) {
				return portals.ExpansionPage{}, "unreviewed_schema"
			}
			continue
		}
		if cols[i] != "" {
			return portals.ExpansionPage{}, "ambiguous_field"
		}
		cols[i] = f.Name
	}
	if slices.Contains(cols, "") {
		return portals.ExpansionPage{}, "missing_projection_field"
	}
	return portals.ExpansionPage{Limit: limit, Columns: cols}, ""
}

type acquisitionPlan struct {
	source *SemanticSource
	base   portals.Result
	page   portals.ExpansionPage
	saved  map[int]portals.Result
}

func (p *acquisitionPlan) field(key string) string {
	for _, name := range p.page.Columns {
		if fieldKey(name) == key {
			return name
		}
	}
	return ""
}

func (p *acquisitionPlan) checkPin(ctx context.Context, root, measure string) (string, error) {
	s := p.source
	base, err := portalcatalog.VerifiedPage(ctx, root, *s.indexed)
	if err != nil {
		return "", err
	}
	q := base.Request
	if base.Mode != sampleMode(s) || q.DatasetID != s.Dataset || q.ResourceID != s.indexed.ResourceID || len(base.Sources) != 2 ||
		base.Sources[0].AccessDate != s.Date || base.Datasets[0].Title != s.Title || len(q.Filters) > 0 || q.GroupBy != "" || q.Offset != 0 {
		return "unverified_catalog_projection", nil
	}
	if isRentSeries(measure) {
		for _, row := range base.Rows {
			if row["ambit_territorial"] != "Municipi" {
				return "unverified_geography", nil
			}
		}
	}
	page, reason := acquisitionProjection(s, measure, base.Datasets[0].Fields)
	if reason != "" {
		return reason, nil
	}
	if base.Mode == "ods_records" {
		page.Limit = min(page.Limit, 100)
	}
	p.base, p.page = base, page
	return "", nil
}

// Use exact scalars from published rows, never interpolated question text.
// A numeric municipal code may have lost leading zeroes. Do not repair it.
func municipalityFilter(local, region *acquisitionPlan, measure, place string) string {
	b := local.base
	b.Request.Columns = local.page.Columns
	w := sampleWindow{Pages: []portals.Result{b}}
	scope, city := singlePlace(w)
	if city == "" || city != place {
		return "municipality_not_verified"
	}
	field, value := region.field(fieldKey(scope)), b.Rows[0][scope].(string)
	key := codeColumn(measure)
	if key != "" {
		col := local.field(key)
		if !constantIdentifier(w, col) {
			return "ambiguous_municipality_code"
		}
		if code, ok := b.Rows[0][col].(string); ok && len(code) == 5 && strings.Trim(code, "0123456789") == "" {
			field, value = region.field(key), code
		}
	}
	if field == "" {
		return "municipality_not_verified"
	}
	region.page.Filters = map[string]string{field: value}
	return ""
}

// This CKAN heading occurs with localized grouped text (including multiple
// dots). Decimal-point parsing would silently change the scale of some rows.
func ambiguousElectricity(s *SemanticSource, id, name string) bool {
	return id == "consumption" && s.Portal == "aoc" && strings.Contains(name, "[") && fieldKey(name) == "consum kwh"
}
