package indicators

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

// ValueRequest deliberately requires the operator to identify the observation
// key. Matching measure names do not identify a population or a time axis.
type ValueRequest struct {
	IntegerCounts bool       `json:"integer_counts,omitempty" jsonschema:"Explicitly compare nonnegative counts for reported_incidents or dwellings after checking publisher definitions. Never overrides incompatible units."`
	Prior         []string   `json:"prior_upstream_sample_ids,omitempty" jsonschema:"Earlier pages of the identical upstream query for a directly linked pair. Requires both current samples on one later day."`
	Left          ValueSide  `json:"left"`
	Right         ValueSide  `json:"right"`
	Keys          []ValueKey `json:"keys" jsonschema:"One to five pairs of exact key fields in the same order. No date truncation or padding."`
}
type ValueKey struct {
	MonthEnds    map[string]int `json:"month_ends,omitempty" jsonschema:"Optional mapping from exact period labels to their final calendar month (1..12). Mark this key as month. Labels stay distinct."`
	Period       string         `json:"period,omitempty" jsonschema:"Optional period component for a coverage check. Mark one year and optionally one month. Exact keys are unchanged."`
	Left         string         `json:"left"`
	Right        string         `json:"right"`
	Municipality bool           `json:"municipality,omitempty" jsonschema:"Resolve this pair using territory_table_ids. Reject unknown or colliding codes."`
}
type ValueSide struct {
	IntegerGrouping string `json:"integer_grouping,omitempty" jsonschema:"For integer_counts only. Optional separator between thousands in text counts. Does not reinterpret JSON numbers."`
	counts          bool
	IDs             []string `json:"sample_ids" jsonschema:"One to eight contiguous civic-expand page IDs from the same query and day."`
	Field           string   `json:"field,omitempty" jsonschema:"Required when multiple fields share this measurement ID."`
	Decimal         string   `json:"decimal,omitempty" jsonschema:"dot or comma for text fractions. Use integer_grouping separately for counts. JSON numbers always use dot."`
	Flags           []string `json:"flags,omitempty" jsonschema:"Up to four projected note or flag fields. Any nonblank value excludes the observation."`
}

type ValueCheck struct {
	Periods       *PeriodEvidence `json:"periods,omitempty"`
	IntegerCounts bool            `json:"integer_counts,omitempty"`
	Prior         *PriorEvidence  `json:"prior_upstream,omitempty"`
	Status        string          `json:"status"`
	Units         UnitMatch       `json:"units"`
	Left          ValueCoverage   `json:"left"`
	Right         ValueCoverage   `json:"right"`
	Common        int             `json:"common_keys"`
	Excluded      int             `json:"excluded_common_keys"`
	Compared      int             `json:"compared"`
	Equal         int             `json:"equal"`
	Different     int             `json:"different"`
	Note          string          `json:"note"`
}
type ValueCoverage struct {
	Field      string           `json:"field"`
	Pages      []portals.Source `json:"page_receipts"`
	Offset     int              `json:"offset"`
	More       bool             `json:"more"`
	Rows       int              `json:"rows"`
	NoKey      int              `json:"unkeyed_rows"`
	Keys       int              `json:"distinct_keys"`
	Duplicates int              `json:"duplicate_keys"`
	Only       int              `json:"unmatched_keys"`
	Flagged    int              `json:"flagged_rows"`
	Missing    int              `json:"missing_rows"`
	Invalid    int              `json:"invalid_rows"`
}

func valueMeasure(s SemanticSource, id string, side ValueSide) (Measure, error) {
	var m Measure
	for _, v := range s.Measures {
		if v.Role == "measurement" && v.ID == id && v.Field != "" && (side.Field == "" || v.Field == side.Field) {
			if m.Field != "" {
				return Measure{}, invalid("multiple measurement fields, select one explicitly")
			}
			m = v
		}
	}
	if side.counts {
		if m.Field == "" || !isCountSeries(id) || (m.Unit != "" && m.Unit != "count") {
			return Measure{}, invalid("integer_counts requires a supported count series without a conflicting published unit")
		}
		m.Unit = "count"
	}
	c, ok := lookupUnit(m.Unit)
	if m.Field == "" || !ok || c.use == describeOnly {
		return Measure{}, invalid("expected a measurement field with a supported numeric unit")
	}
	return m, nil
}

type valueIndex struct {
	ValueCoverage
	cells       map[string]string // canonical rational text, empty for an excluded key
	flaggedKeys map[string]bool
	duplicates  map[string]bool
	aliases     map[string]string
}

func newValueIndex(field string) *valueIndex {
	return &valueIndex{ValueCoverage: ValueCoverage{Field: field}, cells: map[string]string{}, duplicates: map[string]bool{}, aliases: map[string]string{}}
}

func valueText(x any) (string, bool) {
	switch v := x.(type) {
	case json.Number:
		return v.String(), true
	case string:
		return v, true
	}
	return "", false
}

func (v *valueIndex) readNumber(row map[string]any, m Measure, side ValueSide) string {
	for _, field := range side.Flags {
		if x := row[field]; x != nil {
			if text, ok := x.(string); !ok || strings.TrimSpace(text) != "" {
				v.Flagged++
				return ""
			}
		}
	}
	x := row[m.Field]
	raw, ok := valueText(x)
	if x == nil || ok && strings.TrimSpace(raw) == "" {
		v.Missing++
		return ""
	}
	if _, text := x.(string); side.counts {
		// CNMC's numeric column carries a decimal scale even for counts.
		// Accept an integral JSON number only. Never reinterpret text.
		if !text && m.ID == "cnmc_installations" {
			if n, f, found := strings.Cut(raw, "."); found && strings.Trim(f, "0") == "" {
				raw = n
			}
		}
		if ok {
			raw, ok = countText(raw, side.IntegerGrouping, text)
		}
	} else if text && strings.ContainsAny(raw, ",.") {
		switch side.Decimal {
		case "dot":
		case "comma":
			if strings.Contains(raw, ".") {
				ok = false
			}
			raw = strings.ReplaceAll(raw, ",", ".")
		default:
			ok = false
		}
	}
	if ok {
		if m.Unit == "" {
			// Same-field history uses the original published scale. Cross-source
			// checks require a recognized unit in valueMeasure.
			if n, err := sourceDecimal(&mapping{}, raw); err == nil && n != nil {
				return n.RatString()
			}
		} else if n, err := mappedNumber(&mapping{Unit: m.Unit}, raw); err == nil && n != "" {
			return n
		}
	}
	v.Invalid++
	return ""
}

func (v *valueIndex) add(row map[string]any, m Measure, side ValueSide, keys []ValueKey, left bool, areas *territoryIndex) error {
	v.Rows++
	before := v.Flagged
	val := v.readNumber(row, m, side)
	parts := make([]string, len(keys))
	for i, k := range keys {
		field := k.Left
		if !left {
			field = k.Right
		}
		raw, ok := valueText(row[field])
		if !ok || !clean(raw) {
			v.NoKey++
			return nil
		}
		if k.Municipality {
			var err error
			raw, err = mappedArea(areas, v.aliases, "municipality", raw)
			if err != nil {
				return err
			}
		}
		parts[i] = raw
	}
	buf, _ := json.Marshal(parts)
	key := string(buf)
	if v.Flagged > before {
		if v.flaggedKeys == nil {
			v.flaggedKeys = map[string]bool{}
		}
		v.flaggedKeys[key] = true
	}
	if _, exists := v.cells[key]; exists {
		if !v.duplicates[key] {
			v.Duplicates++
			v.duplicates[key] = true
		}
		val = ""
	} else {
		v.Keys++
	}
	v.cells[key] = val
	return nil
}

func validateValueFields(m Measure, side ValueSide, keys []ValueKey, left bool, areas *territoryIndex) ([]string, error) {
	if len(side.IDs) < 1 || len(side.IDs) > 8 {
		return nil, invalid("expected 1..8 sample IDs")
	}
	return seriesColumns(m, side, keys, left, areas)
}
func seriesColumns(m Measure, side ValueSide, keys []ValueKey, left bool, areas *territoryIndex) ([]string, error) {
	if len(keys) < 1 || len(keys) > 5 || len(side.Flags) > 4 || side.Decimal != "" && side.Decimal != "dot" && side.Decimal != "comma" {
		return nil, invalid("expected 1..5 keys, up to 4 flags and dot or comma decimals")
	}
	if side.counts && side.Decimal != "" || side.IntegerGrouping != "" && (!side.counts || (side.IntegerGrouping != "dot" && side.IntegerGrouping != "comma")) {
		return nil, invalid("use integer_grouping only with integer_counts and without decimal")
	}
	fields := append([]string{m.Field}, side.Flags...)
	municipal := false
	for _, k := range keys {
		if k.Municipality {
			if municipal || areas == nil {
				return nil, invalid("one municipal key and pinned boundary tables required for code resolution")
			}
			municipal = true
		}
		if left {
			fields = append(fields, k.Left)
		} else {
			fields = append(fields, k.Right)
		}
	}
	for i, field := range fields {
		if !clean(field) || slices.Contains(fields[:i], field) {
			return nil, invalid("select distinct value, key and flag fields")
		}
	}
	return fields, nil
}

func validateValuePage(base, p portals.Result, fields []string, prev *portals.Result) error {
	if len(base.Datasets) != 1 || len(base.Sources) < 1 || len(p.Sources) != 2 || !reflect.DeepEqual(p.Sources[0], base.Sources[0]) ||
		p.Portal != base.Portal || p.Mode != base.Mode || p.Request.DatasetID != base.Request.DatasetID ||
		p.Request.ResourceID != base.Request.ResourceID || len(p.Rows) == 0 || len(p.Rows) > 500 {
		return invalid("sample does not match the catalog metadata receipt, dataset and resource")
	}
	for _, name := range fields {
		if !slices.Contains(p.Request.Columns, name) ||
			!slices.ContainsFunc(base.Datasets[0].Fields, func(f portals.Field) bool { return f.Name == name }) {
			return invalid("all value, key and flag fields must be in the pinned schema and projected on each page")
		}
	}
	if prev != nil {
		want := prev.Request
		want.Offset += len(prev.Rows)
		if !prev.More || len(prev.Rows) != prev.Request.Limit || !reflect.DeepEqual(p.Request, want) || prev.Sources[1].AccessDate != p.Sources[1].AccessDate {
			return invalid("expected contiguous pages from one query on one access day")
		}
	}
	return nil
}

func readValues(ctx context.Context, root string, s SemanticSource, m Measure, side ValueSide, keys []ValueKey, left bool, areas *territoryIndex, budget *int64) (*valueIndex, error) {
	fields, err := validateValueFields(m, side, keys, left, areas)
	if err != nil {
		return nil, err
	}
	if s.indexed == nil || s.Availability != "sampled" {
		return nil, invalid("values require sampled catalog sources")
	}
	base, err := portalcatalog.VerifiedPage(ctx, root, *s.indexed)
	if err != nil {
		return nil, err
	}
	v := newValueIndex(m.Field)
	var prev *portals.Result
	for _, id := range side.IDs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !snapshot.DigestPattern.MatchString(id) {
			return nil, invalid("invalid expanded sample ID")
		}
		if err := charge(filepath.Join(root, "portal-samples", id+".json"), budget); err != nil {
			return nil, err
		}
		p, err := portals.ReadSample(ctx, root, id)
		if err != nil {
			return nil, err
		}
		if err := validateValuePage(base, p, fields, prev); err != nil {
			return nil, err
		}
		if prev == nil {
			v.Offset = p.Request.Offset
		}
		v.More = p.More
		v.Pages = append(v.Pages, p.Sources[1])
		for _, row := range p.Rows {
			if err := v.add(row, m, side, keys, left, areas); err != nil {
				return nil, err
			}
		}
		prev = &p
	}
	return v, nil
}

func checkValues(a, b *valueIndex, units UnitMatch) *ValueCheck {
	out := &ValueCheck{Left: a.ValueCoverage, Right: b.ValueCoverage, Units: units,
		Note: "Exact arithmetic on unique, usable common keys in these saved windows only. Flagged rows take precedence over missing and invalid values. The operator selects keys and flags. Pages can drift. Agreement does not verify methodology, coverage or independent origin."}
	for key, x := range a.cells {
		y, ok := b.cells[key]
		if !ok {
			continue
		}
		out.Common++
		if x == "" || y == "" {
			out.Excluded++
			continue
		}
		out.Compared++
		if x == y {
			out.Equal++
		} else {
			out.Different++
		}
	}
	out.Left.Only = a.Keys - out.Common
	out.Right.Only = b.Keys - out.Common
	switch {
	case out.Common == 0:
		out.Status = "no_common_keys"
	case out.Compared == 0:
		out.Status = "no_usable_values"
	case out.Different > 0:
		out.Status = "differences"
	case out.Compared != a.Rows || out.Compared != b.Rows || a.More || b.More || a.Offset != 0 || b.Offset != 0:
		out.Status = "equal_on_subset"
	default:
		out.Status = "equal_in_samples"
	}
	return out
}

func compareSamples(ctx context.Context, root string, a, b SemanticSource, id string, q ValueRequest, areas *territoryIndex, fresh *Freshness) (*ValueCheck, error) {
	q.Left.counts, q.Right.counts = q.IntegerCounts, q.IntegerCounts
	l, err := valueMeasure(a, id, q.Left)
	if err != nil {
		return nil, err
	}
	r, err := valueMeasure(b, id, q.Right)
	if err != nil {
		return nil, err
	}
	units := compareUnits(l.Unit, r.Unit)
	if units.Canonical == "" {
		return nil, invalid("expanded value comparison requires compatible units")
	}
	budget := int64(64 << 20)
	x, err := readValues(ctx, root, a, l, q.Left, q.Keys, true, areas, &budget)
	if err != nil {
		return nil, err
	}
	y, err := readValues(ctx, root, b, r, q.Right, q.Keys, false, areas, &budget)
	if err != nil {
		return nil, err
	}
	out := checkValues(x, y, units)
	out.IntegerCounts = q.IntegerCounts
	out.Periods, err = comparePeriods(x, y, q.Keys, fresh)
	if err != nil {
		return nil, err
	}
	if len(q.Prior) > 0 {
		if fresh == nil || fresh.Downstream == "" || fresh.Reason == "reference_on_other_resource" {
			return nil, invalid("prior upstream pages require a direct resource or dataset reference")
		}
		up, copy, side, measure, left := y, x, q.Right, r, false
		if fresh.Downstream == "right" {
			up, copy, side, measure, left = x, y, q.Left, l, true
		}
		prior, err := priorValues(ctx, root, up, copy, side, measure, q.Keys, left, areas, q.Prior, &budget)
		if err != nil {
			return nil, err
		}
		out.Prior = comparePrior(prior, up, copy)
	}
	return out, nil
}
