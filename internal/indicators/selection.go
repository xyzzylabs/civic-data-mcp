package indicators

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// The caller supplies comparable queries, never a quality score or a preferred
// publisher. Resolve provenance from the pinned catalog and recheck all pages.
type SelectionQuery struct {
	CatalogID         string           `json:"catalog_id"`
	Directories       []string         `json:"directory_ids" jsonschema:"Publisher directories for the same catalog and access day. Direct dataset links are required for an automatic choice."`
	TerritoryTableIDs []string         `json:"territory_table_ids,omitempty"`
	Measurement       string           `json:"measurement"`
	IntegerCounts     bool             `json:"integer_counts,omitempty" jsonschema:"Require integer counts for a supported count series."`
	Candidates        []SelectionInput `json:"candidates" jsonschema:"Two to eight distinct catalog sources and their ordered expanded page IDs."`
	Keys              []SelectionKey   `json:"keys" jsonschema:"Aligned fields in candidate order. Identify the year, optional month and at least one scope key."`
	Period            string           `json:"period,omitempty" jsonschema:"latest (default), all, YYYY or YYYY-MM in the declared grain. No fallback to a different period."`
	Minimum           int              `json:"min_usable_percent,omitempty" jsonschema:"Minimum usable fraction of the observed target key union. Default 100. Lower only to explicitly accept a partial result."`
}
type SelectionInput struct {
	ID string `json:"source_id"`
	ValueSide
}
type SelectionKey struct {
	Fields       []string       `json:"fields" jsonschema:"One exact column name per candidate in request order."`
	Scope        bool           `json:"scope,omitempty" jsonschema:"Mark a stable geography or population key. Compared as a set before selecting."`
	Municipality bool           `json:"municipality,omitempty" jsonschema:"Resolve as a scope key using pinned municipal boundaries."`
	Period       string         `json:"period,omitempty" jsonschema:"year or month. Key text stays exact."`
	MonthEnds    map[string]int `json:"month_ends,omitempty" jsonschema:"Optional mapping of reporting labels to final month numbers."`
}
type SourceSelection struct {
	Version     string                `json:"version"`
	Request     SelectionQuery        `json:"request"`
	Status      string                `json:"status"`
	SelectedID  string                `json:"selected_source_id,omitempty"`
	Target      string                `json:"target_period"`
	Observed    int                   `json:"observed_target_keys"`
	Reasons     []string              `json:"reasons"`
	Warnings    []string              `json:"warnings,omitempty"`
	Rows        []Choice              `json:"rows"`
	Total       int                   `json:"total"`
	Comparisons []SelectionComparison `json:"comparisons"`
	Note        string                `json:"note"`
	Digest      string                `json:"result_sha256,omitempty"`
}
type Choice struct {
	Reference
	Edition        *Edition      `json:"edition,omitempty"`
	Role           string        `json:"provenance"`
	Unit           string        `json:"unit"`
	SampleIDs      []string      `json:"sample_ids"`
	Window         ValueCoverage `json:"window"`
	First          string        `json:"first_period,omitempty"`
	Last           string        `json:"last_period,omitempty"`
	LastUsable     string        `json:"last_usable_period,omitempty"`
	Periods        int           `json:"distinct_period_ends"`
	Usable         int           `json:"usable_keys"`
	TargetKeys     int           `json:"target_keys"`
	TargetUsable   int           `json:"target_usable_keys"`
	TargetAbsent   int           `json:"target_absent_keys"`
	TargetFlagged  int           `json:"target_flagged_keys"`
	TargetExcluded int           `json:"target_excluded_keys"`
	Eligible       bool          `json:"eligible" jsonschema:"Passes individual coverage and quality checks. Use only selected_source_id when the overall status is selected."`
	Issues         []string      `json:"issues,omitempty"`
}
type SelectionComparison struct {
	Left            string     `json:"left_id"`
	Right           string     `json:"right_id"`
	Relation        string     `json:"relation,omitempty"`
	Freshness       *Freshness `json:"freshness,omitempty"`
	ReferenceField  string     `json:"reference_field,omitempty"`
	Method          string     `json:"method_status"`
	Documentation   string     `json:"documentation_status"`
	Units           UnitMatch  `json:"units"`
	Compared        int        `json:"compared"`
	Different       int        `json:"different"`
	TargetCompared  int        `json:"target_compared"`
	TargetDifferent int        `json:"target_different"`
}

func selectionRules(_ string, s *jsonschema.Schema) {
	one, two, five, eight, dirs, flags := 1, 2, 5, 8, 24, 4
	low, high := 1., 100.
	territoryRules(s)
	p := s.Properties
	p["measurement"].Pattern = keyPattern.String()
	p["catalog_id"].Pattern = snapshot.DigestPattern.String()
	p["directory_ids"].MinItems, p["directory_ids"].MaxItems = &one, &dirs
	p["directory_ids"].Items.Pattern = snapshot.DigestPattern.String()
	p["period"].Pattern = "^(latest|all|[0-9]{4}(-[0-9]{2})?)$"
	p["min_usable_percent"].Minimum, p["min_usable_percent"].Maximum = &low, &high
	p["candidates"].MinItems, p["candidates"].MaxItems = &two, &eight
	c := p["candidates"].Items.Properties
	c["source_id"].Pattern = snapshot.DigestPattern.String()
	c["sample_ids"].MinItems, c["sample_ids"].MaxItems = &one, &eight
	c["sample_ids"].Items.Pattern = snapshot.DigestPattern.String()
	c["flags"].MaxItems = &flags
	for _, field := range []string{"decimal", "integer_grouping"} {
		c[field].Enum = []any{"dot", "comma"}
	}
	p["keys"].MinItems, p["keys"].MaxItems = &two, &five
	k := p["keys"].Items.Properties
	k["fields"].MinItems, k["fields"].MaxItems = &two, &eight
	k["period"].Enum = []any{"year", "month"}
}

type selectionAxis struct {
	year, month int
	schoolYear  bool
	labels      map[string]int
	scope       []int
}

func (q *SelectionQuery) validate() (selectionAxis, error) {
	a := selectionAxis{year: -1, month: -1}
	if q.Minimum == 0 {
		q.Minimum = 100
	}
	if q.Period == "" {
		q.Period = "latest"
	}
	if q.Minimum < 1 || q.Minimum > 100 || len(q.Candidates) < 2 || len(q.Candidates) > 8 || len(q.Directories) == 0 || len(q.Keys) < 2 || len(q.Keys) > 5 || !snapshot.DigestPattern.MatchString(q.CatalogID) || !keyPattern.MatchString(q.Measurement) {
		return a, invalid("supply a catalog, directories, measurement, 2..8 candidates, 2..5 keys and a percentage from 1 to 100")
	}
	seen := map[string]bool{}
	for _, c := range q.Candidates {
		if !snapshot.DigestPattern.MatchString(c.ID) || seen[c.ID] {
			return a, invalid("select distinct catalog source IDs")
		}
		seen[c.ID] = true
		if len(c.IDs) < 1 || len(c.IDs) > 8 {
			return a, invalid("supply 1..8 pages per source")
		}
		for _, id := range c.IDs {
			if !snapshot.DigestPattern.MatchString(id) || seen[id] {
				return a, invalid("use distinct saved page IDs")
			}
			seen[id] = true
		}
	}
	for i, k := range q.Keys {
		if len(k.Fields) != len(q.Candidates) {
			return a, invalid("one key field per source in candidate order")
		}
		if k.Scope || k.Municipality {
			if k.Period != "" {
				return a, invalid("a period cannot be a scope key")
			}
			a.scope = append(a.scope, i)
		}
		switch k.Period {
		case "year":
			if a.year >= 0 {
				return a, invalid("only one year key is allowed")
			}
			a.year = i
		case "month":
			if a.month >= 0 {
				return a, invalid("only one month key is allowed")
			}
			a.month = i
			a.labels = k.MonthEnds
		case "":
		default:
			return a, invalid("invalid period component")
		}
		if err := validateMonthEnds(k.Period, k.MonthEnds); err != nil {
			return a, err
		}
	}
	if a.year < 0 || len(a.scope) == 0 {
		return a, invalid("mark a year and at least one scope or municipality key")
	}
	a.schoolYear = aggregates[q.Measurement].schoolYear
	if a.schoolYear && a.month >= 0 {
		return a, invalid("a school year cannot have a monthly period")
	}
	if q.Period != "all" && q.Period != "latest" {
		layout := "2006"
		if a.month >= 0 {
			layout = "2006-01"
		}
		if t, err := time.Parse(layout, q.Period); err != nil || t.Year() == 0 || t.Format(layout) != q.Period {
			return a, invalid("period must match the declared year or year-month grain")
		}
	}
	return a, nil
}

type selectionSource struct {
	source  SemanticSource
	measure Measure
	values  *valueIndex
	periods map[string]string
	scopes  map[string]string
}

func (e library) selectSource(ctx context.Context, root string, q SelectionQuery) (SourceSelection, error) {
	return e.runSelection(ctx, root, q, nil)
}

// Discovery may reuse the verified catalog from the same call. The candidate
// definition and all underlying pages are checked on both entry points.
func (e library) runSelection(ctx context.Context, root string, q SelectionQuery, entries []SemanticSource) (SourceSelection, error) {
	axis, err := q.validate()
	if err != nil {
		return SourceSelection{}, err
	}
	if entries == nil {
		scope := Scope{CatalogID: q.CatalogID, Directories: q.Directories}
		entries, _, err = e.collect(ctx, root, &scope)
		if err != nil {
			return SourceSelection{}, err
		}
	}
	if _, ok := aggregates[q.Measurement]; ok {
		annotateAggregates(entries)
	}
	byID := map[string]*SemanticSource{}
	for i := range entries {
		byID[entries[i].ID] = &entries[i]
	}
	if _, ok := aggregates[q.Measurement]; ok {
		if err := verifyAggregateRequest(ctx, root, q, byID); err != nil {
			return SourceSelection{}, err
		}
	}
	areas, err := loadTerritoryIndex(ctx, root, q.TerritoryTableIDs)
	if err != nil {
		return SourceSelection{}, err
	}
	budget := int64(64 << 20)
	var sources []selectionSource
	for i, c := range q.Candidates {
		s := byID[c.ID]
		if s == nil {
			return SourceSelection{}, invalid("unknown source_id in catalog")
		}
		side := c.ValueSide
		side.counts = q.IntegerCounts
		m, err := valueMeasure(*s, q.Measurement, side)
		if err != nil {
			return SourceSelection{}, err
		}
		var keys []ValueKey
		for _, k := range q.Keys {
			keys = append(keys, ValueKey{Left: k.Fields[i], Municipality: k.Municipality})
		}
		v, err := readValues(ctx, root, *s, m, side, keys, true, areas, &budget)
		if err != nil {
			return SourceSelection{}, err
		}
		sources = append(sources, selectionSource{source: *s, measure: m, values: v})
	}
	report, err := evaluateSources(ctx, q, axis, sources)
	if err != nil {
		return SourceSelection{}, err
	}
	report.Digest, err = seal(report)
	return report, err
}

func (a selectionAxis) decode(key string) (string, string, bool) {
	var parts []string
	if json.Unmarshal([]byte(key), &parts) != nil {
		return "", "", false
	}
	var stamp string
	var ok bool
	if a.schoolYear {
		if a.year < 0 || a.year >= len(parts) {
			return "", "", false
		}
		stamp, ok = schoolStart(parts[a.year])
	} else {
		stamp, ok = periodStamp(parts, a.year, a.month, a.labels)
	}
	if !ok {
		return "", "", false
	}
	var scope []string
	for _, i := range a.scope {
		if i >= len(parts) {
			return "", "", false
		}
		scope = append(scope, parts[i])
	}
	raw, _ := json.Marshal(scope)
	return stamp, string(raw), true
}

func addReason(reasons *[]string, reason string) {
	if !slices.Contains(*reasons, reason) {
		*reasons = append(*reasons, reason)
	}
}
