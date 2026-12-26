// Package indicators matches source definitions and compares verified local series.
package indicators

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

type library []regions.Pack

func Tools(lib []regions.Pack) []module.Tool {
	e := library(lib)
	return []module.Tool{
		InspectTool(),
		contracts.Contextual("find_source", "Find saved sources by question in English, Catalan, Spanish or Russian. Resolve a supported area or network and period, then run select_source on comparable local observations. Inspect reasons before using a choice.", e.findSource, findRules),
		contracts.Contextual("select_source", "Choose a saved source for the latest, requested or full reporting window. Verify comparable expanded samples, quality and publisher links. Return review_required on insufficient evidence.", e.selectSource, selectionRules),
		contracts.Contextual("source_history", "Trace publisher directory records or replay ordered versions of a portal query or pinned CSV/Parquet table. Compare numeric fields on exact keys. Partial windows cannot prove deletions.", sourceHistory, historyRules),
		contracts.Contextual("semantic_catalog", "Inventory field meanings and cited publisher documentation hints. Summary before filters. Use list_indicators for reviewed comparisons.", e.semantic, semanticRules),
		contracts.Contextual("audit_equivalence", "Compare labels, measurements, units, methods and territories. Use linked_only to check publication lag, freshness_status to filter or values to compare samples. No automatic merging.", e.audit, semanticRules),
		contracts.Contextual("list_indicators", "List fields and measures across all pack releases and reviewed mappings. Use comparison_only for comparison contracts and semantic_catalog for portal collections.", e.list, refine),
		contracts.Contextual("match_indicators", "Match source_key and indicator by measurement contract, or scan a saved catalog_id using portal and dataset_id for cross-portal candidates. Review methodology before comparison.", e.match, refine),
		contracts.Contextual("compare_territories", "Compare the same indicator on common periods in two territories. Check units, population, methodology, clock and observed coverage. No imputation.", e.compare, refine),
	}
}
func territoryRules(s *jsonschema.Schema) {
	if p := s.Properties["territory_table_ids"]; p != nil {
		n := 16
		p.MaxItems = &n
		p.Items.Pattern = "^[0-9a-f]{64}$"
	}
}
func semanticRules(name string, s *jsonschema.Schema) {
	territoryRules(s)
	if name == "semantic_catalog" {
		for _, grain := range structureGrains {
			s.Properties["sample_grain"].Enum = append(s.Properties["sample_grain"].Enum, grain)
		}
		for _, feature := range structureChoices {
			s.Properties["structure"].Enum = append(s.Properties["structure"].Enum, feature)
		}
		s.Properties["acquisition"].Enum = []any{"all", "eligible", "excluded"}
		s.Properties["documentation_status"].Enum = []any{"unlinked", "no_text", "hints", "no_hints", "conflict"}
		s.Properties["documentation_axis"].Enum = []any{"method", "operation", "grain", "quality", "scope", "denominator"}
	} else {
		s.Properties["documentation_status"].Enum = docStatusChoices()
		s.Properties["freshness_status"].Enum = freshnessChoices()
		v := s.Properties["values"].Properties
		one, keys, pages, flags := 1, 5, 8, 4
		v["keys"].MinItems, v["keys"].MaxItems = &one, &keys
		v["keys"].Items.Properties["period"].Enum = []any{"year", "month"}
		previous := v["prior_upstream_sample_ids"]
		previous.MinItems, previous.MaxItems = &one, &pages
		previous.Items.Pattern = snapshot.DigestPattern.String()
		for _, name := range []string{"left", "right"} {
			side := v[name].Properties
			side["sample_ids"].MinItems, side["sample_ids"].MaxItems = &one, &pages
			side["sample_ids"].Items.Pattern = snapshot.DigestPattern.String()
			side["flags"].MaxItems = &flags
			side["decimal"].Enum = []any{"dot", "comma"}
			side["integer_grouping"].Enum = []any{"dot", "comma"}
		}
	}
	if p := s.Properties["measurement"]; p != nil {
		p.Pattern = keyPattern.String()
	}
	s.Properties["origin"].Enum = []any{"pack", "catalog", "directory", "table", "mapping", "capture", "snapshot", "transit"}
	for _, k := range []string{"catalog_id", "table_id", "source_id", "left_id", "right_id"} {
		if p := s.Properties[k]; p != nil {
			p.Pattern = "^[0-9a-f]{64}$"
		}
	}
	if p := s.Properties["unit_status"]; p != nil {
		p.Enum = []any{"same", "convertible", "adapter_normalized", "incompatible", "unknown", "ambiguous"}
		s.Properties["method_status"].Enum = []any{"same_contract", "different_contract", "same_method_hint", "same_operation_hint", "conflicting_hints", "unknown", "ambiguous"}
		s.Properties["territory_status"].Enum = []any{"unknown", "ambiguous", "unresolved", "different_levels", "different_systems", "same_keys", "overlapping_keys", "disjoint_keys", "partial_keys"}
	}
	if p := s.Properties["sample_status"]; p != nil {
		p.Enum = []any{"unavailable", "empty_sample", "shared_capture", "identical_sample_rows", "different_sample_rows"}
	}
	n := 24
	s.Properties["directory_ids"].MaxItems = &n
	lo, hi := 0., 100000.
	s.Properties["offset"].Minimum = &lo
	s.Properties["offset"].Maximum = &hi
	if p := s.Properties["status"]; p != nil {
		p.Enum = []any{"contract", "described", "unclassified", "metadata_only"}
	}
}
func refine(name string, s *jsonschema.Schema) {
	territoryRules(s)
	if name == "match_indicators" {
		s.OneOf = []*jsonschema.Schema{{Required: []string{"source_key", "indicator"}}, {Required: []string{"catalog_id", "portal", "dataset_id"}}}
		s.Properties["catalog_id"].Pattern = "^[0-9a-f]{64}$"
	}

	if x := s.Properties["offset"]; x != nil {
		lo, hi := 0., float64(maxEntries)
		x.Minimum = &lo
		x.Maximum = &hi
	}
	if x := s.Properties["min_overlap"]; x != nil {
		lo, hi := 1., float64(maxPeriods)
		x.Minimum = &lo
		x.Maximum = &hi
	}
}

const (
	maxEntries = 4096
	maxPeriods = 20000
)

type Definition struct {
	Descriptive    bool                 `json:"descriptive_only,omitempty" jsonschema:"If true this field cannot authorize comparison or aggregation."`
	Role           string               `json:"role,omitempty"`
	Basis          string               `json:"basis,omitempty"`
	Indicator      string               `json:"indicator"`
	Label          string               `json:"label"`
	SourceKey      string               `json:"source_key"`
	Dataset        string               `json:"dataset_id"`
	Publisher      string               `json:"publisher"`
	SourceURL      string               `json:"source_url"`
	AccessDate     string               `json:"access_date"`
	InputSHA       string               `json:"input_sha256"`
	SnapshotID     string               `json:"snapshot_id,omitempty"`
	TableID        string               `json:"table_id,omitempty"`
	MappingSHA     string               `json:"mapping_sha256,omitempty"`
	Origin         string               `json:"origin"`
	Installed      bool                 `json:"installed"`
	City           string               `json:"city,omitempty"`
	TerritoryField string               `json:"territory_field,omitempty"`
	TerritoryLevel string               `json:"territory_level"`
	PeriodField    string               `json:"period_field,omitempty"`
	Month          string               `json:"month,omitempty"`
	Edition        string               `json:"edition,omitempty"`
	Start          string               `json:"start" jsonschema:"Inclusive first period label, local offset or edition."`
	End            string               `json:"end_exclusive"`
	Stations       []string             `json:"stations,omitempty"`
	Point          *snapshot.PowerPoint `json:"model_point,omitempty"`
	SourceField    string               `json:"source_field"`
	SourceUnit     string               `json:"source_unit"`
	Unit           string               `json:"unit" jsonschema:"Canonical unit after conversion."`
	Method         string               `json:"method"`
	Universe       string               `json:"universe"`
	Quality        string               `json:"quality"`
	Grain          string               `json:"grain"`
	Clock          string               `json:"clock"`
	Summary        string               `json:"summary" jsonschema:"Comparison statistic over jointly usable periods."`
}
type entry struct {
	Definition
	mapping *mapping
}
type PageRequest struct {
	Limit  int `json:"limit,omitempty"`
	Offset int `json:"offset,omitempty"`
}
type ListRequest struct {
	ComparisonOnly bool `json:"comparison_only,omitempty" jsonschema:"Return only definitions supported by compare_territories."`
	PageRequest
	Indicator string `json:"indicator,omitempty" jsonschema:"Exact indicator ID, such as temperature_c or precipitation_mm."`
	SourceKey string `json:"source_key,omitempty"`
	City      string `json:"city,omitempty" jsonschema:"Exact city slug for pack sources."`
	Month     string `json:"month,omitempty" jsonschema:"Declared monthly release in YYYY-MM."`
	Publisher string `json:"publisher,omitempty"`
}
type MatchRequest struct {
	PageRequest
	SourceKey string `json:"source_key,omitempty"`
	Indicator string `json:"indicator,omitempty"`
	CrossOnly bool   `json:"cross_publisher_only,omitempty" jsonschema:"Only in source_key mode. Portal identity alone cannot establish publisher identity."`
	CatalogID string `json:"catalog_id,omitempty"`
	Portal    string `json:"portal,omitempty"`
	Dataset   string `json:"dataset_id,omitempty"`
}
type Page[T any] struct {
	Anchor        *Definition  `json:"anchor,omitempty"`
	CatalogID     string       `json:"catalog_id,omitempty"`
	CatalogAnchor *CatalogItem `json:"catalog_anchor,omitempty"`
	Total         int          `json:"total"`
	Rows          []T          `json:"rows"`
	Next          *int         `json:"next_offset,omitempty"`
	Note          string       `json:"note"`
}
type Candidate struct {
	Alignment  *MeasureMatch `json:"alignment,omitempty"`
	Definition *Definition   `json:"definition,omitempty"`
	Catalog    *CatalogItem  `json:"catalog,omitempty"`
	Match      string        `json:"match" jsonschema:"equivalent_definition or related_only for semantic mappings. shared_artifact, schema_candidate or title_candidate for saved catalogs."`
	Cross      *bool         `json:"different_publisher,omitempty"`
	SameWindow *bool         `json:"same_window,omitempty"`
	SameInput  *bool         `json:"same_input,omitempty"`
	Reasons    []string      `json:"reasons"`
}

func fail(code, msg string) error { return &snapshot.Error{Code: code, Message: msg} }
func invalid(msg string) error    { return fail("invalid_request", msg) }
func page[T any](q PageRequest, rows []T, anchor *Definition) (Page[T], error) {
	if q.Limit == 0 {
		q.Limit = 20
	}
	p := Page[T]{Anchor: anchor, Total: len(rows), Rows: []T{}, Note: "Publisher and operator metadata are untrusted descriptions. Only compare_territories checks the selected bytes and observed overlap. Equivalent definitions can cover different populations by place and share upstream inputs."}
	start := min(q.Offset, len(rows))
	end := min(start+q.Limit, len(rows))
	p.Rows = append(p.Rows, rows[start:end]...)
	if end < len(rows) {
		p.Next = &end
	}
	b, err := json.Marshal(p)
	if err != nil || len(b) > 512<<10 {
		return Page[T]{}, fail("budget_exceeded", "reduce page size")
	}
	return p, nil
}
func (e library) list(ctx context.Context, root string, q ListRequest) (Page[Definition], error) {
	if q.Month != "" {
		if _, err := time.Parse("2006-01", q.Month); err != nil {
			return Page[Definition]{}, invalid("expected YYYY-MM")
		}
	}
	all, err := e.load(ctx, root)
	if err != nil {
		return Page[Definition]{}, err
	}
	var rows []Definition
	for _, d := range all {
		if q.ComparisonOnly && d.Descriptive || q.City != "" && q.City != d.City || q.Month != "" && q.Month != d.Month || q.SourceKey != "" && q.SourceKey != d.SourceKey || q.Indicator != "" && q.Indicator != d.Indicator || q.Publisher != "" && q.Publisher != d.Publisher {
			continue
		}
		rows = append(rows, d.Definition)
	}
	return page(q.PageRequest, rows, nil)
}
func find(all []entry, key, indicator string) (entry, error) {
	for _, d := range all {
		if d.SourceKey == key && d.Indicator == indicator {
			return d, nil
		}
	}
	return entry{}, invalid("unknown source_key and indicator pair. Check list_indicators on the same store and pack selection")
}
func differences(a, b Definition) []string {
	var issues []string
	if a.Descriptive || b.Descriptive {
		issues = append(issues, "descriptive_only")
	}
	for _, v := range [][3]string{{"origin", a.Origin, b.Origin}, {"indicator", a.Indicator, b.Indicator}, {"unit", a.Unit, b.Unit}, {"method", a.Method, b.Method}, {"universe", a.Universe, b.Universe}, {"territory_level", a.TerritoryLevel, b.TerritoryLevel}, {"quality", a.Quality, b.Quality}, {"grain", a.Grain, b.Grain}, {"clock", a.Clock, b.Clock}, {"summary", a.Summary, b.Summary}} {
		if v[0] == "method" && sameMethod(v[1], v[2]) || v[0] == "territory_level" && territoryLevel(v[1]) == territoryLevel(v[2]) {
			continue
		}
		if v[1] != v[2] {
			issues = append(issues, v[0]+"_differs")
		}
	}
	return issues
}
func (e library) match(ctx context.Context, root string, q MatchRequest) (Page[Candidate], error) {
	if q.CatalogID != "" {
		if q.SourceKey != "" || q.Indicator != "" || q.CrossOnly || q.Portal == "" || q.Dataset == "" {
			return Page[Candidate]{}, invalid("catalog matching requires only catalog_id, portal and dataset_id plus pagination")
		}
		return catalogMatches(ctx, root, q)
	}
	if q.Portal != "" || q.Dataset != "" {
		return Page[Candidate]{}, invalid("choose one match mode")
	}

	all, err := e.load(ctx, root)
	if err != nil {
		return Page[Candidate]{}, err
	}
	a, err := find(all, q.SourceKey, q.Indicator)
	if err != nil {
		return Page[Candidate]{}, err
	}
	var rows []Candidate
	for _, d := range all {
		rel := relation(publisherKey(d.Publisher), publisherKey(a.Publisher))
		cross := rel == "different_labels"
		if d.SourceKey == a.SourceKey || d.Indicator != a.Indicator || q.CrossOnly && !cross {
			continue
		}
		window, input := a.Start == d.Start && a.End == d.End, a.InputSHA == d.InputSHA
		v := Candidate{Definition: &d.Definition, Cross: &cross, SameWindow: &window, SameInput: &input, Match: "related_only"}
		if rel == "unknown" {
			v.Cross = nil
		}
		if a.Descriptive || d.Descriptive {
			v.SameWindow = nil
		}
		if !a.Descriptive && !d.Descriptive {
			m := reviewedMatch(a.Definition, d.Definition)
			v.Alignment = &m
		}
		v.Reasons = differences(a.Definition, d.Definition)
		if len(v.Reasons) == 0 {
			v.Match = "equivalent_definition"
			v.Reasons = []string{"same_measurement_contract"}
		}
		if a.SourceUnit != d.SourceUnit && a.Unit == d.Unit {
			v.Reasons = append(v.Reasons, "normalize_units")
		}
		if !window && v.SameWindow != nil {
			v.Reasons = append(v.Reasons, "window_differs")
		}
		if input {
			v.Reasons = append(v.Reasons, "shared_input_bytes")
		}
		if !a.Installed || !d.Installed {
			v.Reasons = append(v.Reasons, "installation_required")
		}
		rows = append(rows, v)
	}
	slices.SortStableFunc(rows, func(a, b Candidate) int {
		if a.Match != b.Match {
			return cmp.Compare(a.Match, b.Match)
		}
		if (a.SameWindow != nil && *a.SameWindow) != (b.SameWindow != nil && *b.SameWindow) {
			if a.SameWindow != nil && *a.SameWindow {
				return -1
			}
			return 1
		}
		if (a.Cross != nil && *a.Cross) != (b.Cross != nil && *b.Cross) {
			if a.Cross != nil && *a.Cross {
				return -1
			}
			return 1
		}
		return 0
	})
	return page(q.PageRequest, rows, &a.Definition)
}
