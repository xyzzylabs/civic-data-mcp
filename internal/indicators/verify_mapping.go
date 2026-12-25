package indicators

import (
	"context"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

// MappingCheck covers only the declared columns. It exposes counts and
// evidence digests without copying territory identifiers or measured values.
type MappingCheck struct {
	LeftTerritories   int      `json:"left_indicator_territories"`
	RightTerritories  int      `json:"right_indicator_territories"`
	CommonTerritories int      `json:"common_indicator_territories"`
	Status            string   `json:"status"`
	Reasons           []string `json:"reasons"`
	MappingSHA        string   `json:"mapping_sha256"`
	LeftTable         string   `json:"left_table_id"`
	RightTable        string   `json:"right_table_id"`
	LeftSHA           string   `json:"left_input_sha256"`
	RightSHA          string   `json:"right_input_sha256"`
	TerritoryBasis    string   `json:"territory_basis"`
	Indicators        int      `json:"common_indicators"`
	LeftCells         int      `json:"left_cells"`
	RightCells        int      `json:"right_cells"`
	LeftGaps          int64    `json:"left_gaps" jsonschema:"Absent or missing cells within each observed territory's declared calendar."`
	RightGaps         int64    `json:"right_gaps"`
	LeftOnly          int      `json:"left_only_keys"`
	RightOnly         int      `json:"right_only_keys"`
	MissingDiff       int      `json:"missingness_differences"`
	Equal             int      `json:"equal_values"`
	Different         int      `json:"different_values"`
	Note              string   `json:"note"`
}

const maxMappingCells = 200000

type cellKey struct{ territory, period string }
type projection struct {
	area, period, value int
	format              string
	periods             int64
	territories         map[string]string
	values              map[cellKey]string
}

// Normalize the decimal text exactly. A float64 round-trip can collapse
// distinct integers (starting at 2^53) and obscure affine unit differences.
func mappedNumber(m *mapping, raw string) (string, error) {
	x, err := mappedDecimal(m, raw)
	if err != nil || x == nil {
		return "", err
	}
	return x.RatString(), nil
}

// Both table comparisons and exact equivalence use this parser and unit
// registry. Only the numerical summary path rounds to floating point.
func sourceDecimal(m *mapping, raw string) (*big.Rat, error) {
	n := strings.TrimSpace(raw)
	if raw == tables.Null || n == "" || slices.Contains(m.Missing, raw) {
		return nil, nil
	}
	if len(n) > 40 || !numeric.MatchString(n) {
		return nil, invalid("invalid mapped number, check missing_values")
	}
	x, ok := new(big.Rat).SetString(n)
	if !ok {
		return nil, invalid("invalid mapped number")
	}
	return x, nil
}

func mappedDecimal(m *mapping, raw string) (*big.Rat, error) {
	x, err := sourceDecimal(m, raw)
	if err != nil || x == nil {
		return nil, err
	}
	c, ok := lookupUnit(m.Unit)
	if !ok || c.use == describeOnly {
		return nil, invalid("unsupported mapped unit")
	}
	return x.Mul(x, c.scale).Add(x, c.offset), nil
}

// A verified crosswalk can align two publishers but must never merge
// different keys inside one series, even if the periods are disjoint.
func mappedArea(index *territoryIndex, seen map[string]string, level, raw string) (string, error) {
	if !clean(raw) {
		return "", invalid("invalid mapped territory")
	}
	key, err := territoryKey(index, level, raw)
	if err != nil {
		return "", err
	}
	if prev, ok := seen[key]; ok {
		if prev != raw {
			return "", invalid("ambiguous territory aliases in one source")
		}
	} else {
		seen[strings.Clone(key)] = strings.Clone(raw)
	}
	return key, nil
}

// Scan once per side. Null cells occupy keys too.
func readProjection(ctx context.Context, root string, s SemanticSource, index *territoryIndex) (map[string]projection, int, int64, error) {
	var count int
	data := map[string]projection{}
	scope, err := tables.Scan(ctx, root, s.TableID, nil, func(cols, row []string) error {
		if count+len(s.defs) > maxMappingCells {
			return fail("budget_exceeded", "at most 200000 mapped cells per table")
		}
		for _, d := range s.defs {
			m := d.mapping
			p, ok := data[d.Indicator]
			if !ok {
				p = projection{area: slices.Index(cols, m.TerritoryField), period: slices.Index(cols, m.PeriodField), value: slices.Index(cols, m.ValueField),
					territories: map[string]string{}, values: map[cellKey]string{}}
				if p.area < 0 || p.period < 0 || p.value < 0 {
					return invalid("expected mapped visible columns")
				}
				labels, err := m.labels()
				if err != nil {
					return err
				}
				p.periods = int64(len(labels))
				p.format = map[string]string{"day": time.DateOnly, "month": "2006-01", "year": "2006"}[m.Grain]
				data[d.Indicator] = p
			}
			area, period := row[p.area], row[p.period]
			if len(period) != len(p.format) || !clean(area) || period < m.Start || period >= m.End {
				return invalid("invalid territory or period outside declared range")
			}
			if _, err := time.Parse(p.format, period); err != nil {
				return invalid("invalid mapped period")
			}
			area, err := mappedArea(index, p.territories, m.TerritoryLevel, area)
			if err != nil {
				return err
			}
			key := cellKey{strings.Clone(area), strings.Clone(period)}
			if _, exists := p.values[key]; exists {
				return invalid("duplicate territory-period key in mapped table")
			}
			v, err := mappedNumber(m, row[p.value])
			if err != nil {
				return err
			}
			p.values[key] = v

			count++
		}
		return nil
	})
	if err != nil {
		return nil, 0, 0, err
	}
	if count == 0 || !scope.Complete || scope.Table == nil || scope.Table.Pin.SHA256 != s.SHA {
		return nil, 0, 0, invalid("expected a complete nonempty mapped table with matching pin")
	}
	var gaps int64
	for _, p := range data {
		gaps += p.periods * int64(len(p.territories))
		for _, v := range p.values {
			if v != "" {
				gaps--
			}
		}
	}
	return data, count, gaps, nil
}

func verifyMappings(ctx context.Context, root string, left, right SemanticSource, index *territoryIndex) (MappingCheck, error) {
	if err := ctx.Err(); err != nil {
		return MappingCheck{}, err
	}
	out := MappingCheck{
		Status: "contract_differs", Reasons: []string{},
		LeftTable: left.TableID, RightTable: right.TableID, LeftSHA: left.SHA, RightSHA: right.SHA,
		Note: "Reviewed projection only. Code identity and measurement definitions rely on operator mappings. Matching files or publisher labels cannot establish independent provenance.",
	}
	out.TerritoryBasis = "raw_codes"
	if index != nil {
		out.TerritoryBasis = "verified_municipality_codes"
	}
	definitions := func(s SemanticSource) (map[string]Definition, error) {
		if len(s.defs) == 0 || len(s.defs) > 128 {
			return nil, invalid("expected reviewed table mappings on each side")
		}
		result := map[string]Definition{}
		for _, d := range s.defs {
			if out.MappingSHA == "" {
				out.MappingSHA = d.MappingSHA
			}
			if d.mapping == nil || d.Origin != "operator" || d.MappingSHA == "" || d.MappingSHA != out.MappingSHA || d.TableID != s.TableID || d.InputSHA != s.SHA || d.Publisher != s.Publisher || d.SourceKey != s.SourceKey || result[d.Indicator].Indicator != "" {
				return nil, invalid("ambiguous or inconsistent mappings")
			}
			if index != nil && territoryLevel(d.TerritoryLevel) != "municipality" {
				return nil, invalid("territory_table_ids require municipal mappings")
			}
			result[d.Indicator] = d.Definition
		}
		return result, nil
	}
	a, err := definitions(left)
	if err != nil {
		return MappingCheck{}, err
	}
	b, err := definitions(right)
	if err != nil {
		return MappingCheck{}, err
	}
	for id, x := range a {
		y, ok := b[id]
		if !ok {
			continue
		}
		out.Indicators++
		out.Reasons = append(out.Reasons, differences(x, y)...)
		if x.Start != y.Start || x.End != y.End {
			out.Reasons = append(out.Reasons, "window_differs")
		}
	}
	if out.Indicators != len(a) || out.Indicators != len(b) {
		out.Reasons = append(out.Reasons, "indicator_set_differs")
	}
	if len(out.Reasons) > 0 {
		slices.Sort(out.Reasons)
		out.Reasons = slices.Compact(out.Reasons)
		return out, nil
	}
	x, n, gaps, err := readProjection(ctx, root, left, index)
	if err != nil {
		return MappingCheck{}, err
	}
	out.LeftCells, out.LeftGaps = n, gaps
	y, n, gaps, err := readProjection(ctx, root, right, index)
	if err != nil {
		return MappingCheck{}, err
	}
	out.RightCells, out.RightGaps = n, gaps
	out.RightOnly = n
	for id, p := range x {
		out.LeftTerritories += len(p.territories)
		out.RightTerritories += len(y[id].territories)
		for code := range p.territories {
			if _, ok := y[id].territories[code]; ok {
				out.CommonTerritories++
			}
		}
		for key, v := range p.values {
			if err := ctx.Err(); err != nil {
				return MappingCheck{}, err
			}
			w, ok := y[id].values[key]
			if !ok {
				out.LeftOnly++
				continue
			}
			out.RightOnly--
			switch {
			case (v == "") != (w == ""):
				out.MissingDiff++
			case v != w:
				out.Different++
			case v != "":
				out.Equal++
			}
		}
	}
	if out.LeftOnly+out.RightOnly != 0 {
		out.Reasons = append(out.Reasons, "keys_differ")
	}
	if out.MissingDiff != 0 {
		out.Reasons = append(out.Reasons, "missingness_differs")
	}
	if out.Different != 0 {
		out.Reasons = append(out.Reasons, "observations_differ")
	}
	if out.LeftGaps+out.RightGaps != 0 {
		out.Reasons = append(out.Reasons, "incomplete_calendar")
	}
	switch {
	case left.TableID == right.TableID || left.SHA == right.SHA:
		out.Status = "shared_input"
		out.Reasons = append(out.Reasons, "shared_input_bytes")
	case publisherKey(left.Publisher) == "" || publisherKey(right.Publisher) == "":
		out.Status = "publisher_unknown"
		out.Reasons = append(out.Reasons, "missing_publisher_label")
	case publisherKey(left.Publisher) == publisherKey(right.Publisher):
		out.Status = "same_publisher"
		out.Reasons = append(out.Reasons, "same_publisher_label")
	case out.LeftOnly+out.RightOnly+out.MissingDiff != 0:
		out.Status = "coverage_differs"
	case out.Different != 0:
		out.Status = "values_differ"
	case out.LeftGaps+out.RightGaps != 0:
		out.Status = "partial_coverage"
	default:
		out.Status = "equivalent_projection"
		out.Reasons = append(out.Reasons, "same_contract_keys_and_normalized_values")
	}
	return out, nil
}
