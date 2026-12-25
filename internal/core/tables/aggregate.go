package tables

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"slices"
	"sort"
	"strings"
)

// AggregateRequest reads pinned CSV or flat Parquet cells. No SQL, file paths,
// coercion of codes or implicit interpretation of publisher sentinels.
type AggregateRequest struct {
	TableID  string            `json:"table_id,omitempty" jsonschema:"One pinned CSV or flat Parquet table ID."`
	TableIDs []string          `json:"table_ids,omitempty" jsonschema:"Two to sixteen ordered homogeneous CSV or Parquet partitions of one dataset."`
	GroupBy  []string          `json:"group_by,omitempty" jsonschema:"Up to four exact text fields. Blank keys remain separate groups."`
	Filters  map[string]string `json:"filters,omitempty" jsonschema:"Exact text equality on up to eight columns before grouping."`
	Value    string            `json:"value,omitempty" jsonschema:"Optional decimal measurement column. Do not sum identifiers or categories."`
	Order    string            `json:"order,omitempty" jsonschema:"key (default) or descending rows with ties by key."`
	Offset   int               `json:"offset,omitempty"`
	Limit    int               `json:"limit,omitempty"`
}

type DecimalStats struct {
	Valid   int    `json:"valid"`
	Missing int    `json:"missing"`
	Invalid int    `json:"invalid"`
	Zeros   int    `json:"zeros"`
	Sum     string `json:"sum,omitempty"`
	Min     string `json:"min,omitempty"`
	Max     string `json:"max,omitempty"`
}
type AggregateGroup struct {
	Key     []string      `json:"key"`
	Rows    int           `json:"rows"`
	Numeric *DecimalStats `json:"numeric,omitempty"`
}
type AggregateResult = Aggregation[Scope]

// Aggregation allows the caller to retain its original scope schema while
// sharing one implementation of the numeric and evidence calculations.
type Aggregation[S any] struct {
	Version       string           `json:"version"`
	Request       AggregateRequest `json:"request"`
	Scope         S                `json:"scope"`
	SelectedRows  int              `json:"selected_rows"`
	NullGroupRows int              `json:"null_group_rows,omitempty" jsonschema:"Rows passing filters but excluded from grouping because at least one group key is null."`
	FilteredRows  int              `json:"filtered_rows"`
	Numeric       *DecimalStats    `json:"numeric,omitempty"`
	TotalGroups   int              `json:"total_groups"`
	Groups        []AggregateGroup `json:"groups"`
	GroupsSHA256  string           `json:"groups_sha256" jsonschema:"SHA-256 of every group in key order as Go JSON lines, independent of pagination."`
	NextOffset    *int             `json:"next_offset,omitempty"`
	Note          string           `json:"note"`
	ResultSHA256  string           `json:"result_sha256,omitempty"`
}

type accumulator struct {
	stats       DecimalStats
	sum, lo, hi big.Int
}

// Fixed scale is internal only. Return exact canonical decimals as strings
// so large totals survive clients that use IEEE 754 numbers for JSON.
func decimalCell(raw string, dst *big.Int) string {
	raw = strings.TrimSpace(raw)
	if raw == Null || raw == "" {
		return "missing"
	}
	if len(raw) > 40 {
		return "invalid"
	}
	neg := raw[0] == '-'
	if neg || raw[0] == '+' {
		raw = raw[1:]
	}
	a, b, dot := strings.Cut(raw, ".")
	if a == "" || (dot && b == "") || len(b) > 18 || len(a)+len(b) > 38 {
		return "invalid"
	}
	digits := a + b
	for i := range len(digits) {
		if digits[i] < '0' || digits[i] > '9' {
			return "invalid"
		}
	}
	dst.SetString(digits+"000000000000000000"[len(b):], 10)
	if neg {
		dst.Neg(dst)
	}
	return ""
}

func decimalText(n *big.Int) string {
	s := strings.TrimPrefix(n.String(), "-")
	if len(s) <= 18 {
		s = strings.Repeat("0", 19-len(s)) + s
	}
	p := len(s) - 18
	s = strings.TrimRight(strings.TrimRight(s[:p]+"."+s[p:], "0"), ".")
	if n.Sign() < 0 {
		return "-" + s
	}
	return s
}

func (a *accumulator) add(x *big.Int, reason string) {
	switch reason {
	case "invalid":
		a.stats.Invalid++
	case "missing":
		a.stats.Missing++
	default:
		if a.stats.Valid == 0 || x.Cmp(&a.lo) < 0 {
			a.lo.Set(x)
		}
		if a.stats.Valid == 0 || x.Cmp(&a.hi) > 0 {
			a.hi.Set(x)
		}
		if x.Sign() == 0 {
			a.stats.Zeros++
		}
		a.sum.Add(&a.sum, x)
		a.stats.Valid++
	}
}
func (a *accumulator) summary() *DecimalStats {
	if a == nil {
		return nil
	}
	s := a.stats
	if s.Valid > 0 {
		s.Sum = decimalText(&a.sum)
		s.Min = decimalText(&a.lo)
		s.Max = decimalText(&a.hi)
	}
	return &s
}

type csvBucket struct {
	rows    int
	numbers *accumulator
}

const MaxGroups = 100000

func Aggregate(ctx context.Context, root string, q AggregateRequest) (AggregateResult, error) {
	return AggregateWithScope(ctx, root, q, func(s Scope) Scope { return s })
}

// AggregateWithScope hashes the final result with the caller's scope.
func AggregateWithScope[S any](ctx context.Context, root string, q AggregateRequest, adapt func(Scope) S) (Aggregation[S], error) {
	if q.Order == "" {
		q.Order = "key"
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Offset < 0 || q.Offset > MaxGroups || q.Limit < 1 || q.Limit > 20 || len(q.GroupBy) > 4 || len(q.Filters) > 8 || q.Order != "key" && q.Order != "rows" {
		return Aggregation[S]{}, invalid("invalid aggregate order, pagination, filters or group_by")
	}
	var fields []string
	for k := range q.Filters {
		fields = append(fields, k)
	}
	sort.Strings(fields)
	value := -1
	var totals *accumulator
	if q.Value != "" {
		totals = &accumulator{}
	}
	groups := map[string]*csvBucket{}
	var keys []string
	var groupPos, filterPos []int
	var x big.Int
	selected, keyBytes, nullGroups := 0, 0, 0
	scope, err := Scan(ctx, root, q.TableID, q.TableIDs, func(names, row []string) error {
		if groupPos == nil {
			var err error
			if groupPos, err = Positions(names, q.GroupBy); err != nil {
				return err
			}
			if filterPos, err = Positions(names, fields); err != nil {
				return err
			}
			if q.Value != "" {
				value = slices.Index(names, q.Value)
				if value < 0 {
					return invalid("unknown numeric column")
				}
			}
		}
		for i, j := range filterPos {
			if row[j] == Null || row[j] != q.Filters[fields[i]] {
				return nil
			}
		}
		var parts [4]string
		for i, j := range groupPos {
			if row[j] == Null {
				nullGroups++
				return nil
			}
			if len(row[j]) > 1024 {
				return fail("budget_exceeded", "group value exceeds 1024 bytes")
			}
			parts[i] = row[j]
		}
		selected++
		key := strings.Join(parts[:len(groupPos)], "\x00")
		g := groups[key]
		if g == nil {
			keyBytes += len(key)
			if len(groups) >= MaxGroups || keyBytes > 32<<20 {
				return fail("budget_exceeded", "exceeded 100000 groups or 32 MiB of keys")
			}
			key = strings.Clone(key)
			g = &csvBucket{}
			if value >= 0 {
				g.numbers = &accumulator{}
			}
			groups[key] = g
			keys = append(keys, key)
		}
		g.rows++
		if value >= 0 {
			reason := decimalCell(row[value], &x)
			totals.add(&x, reason)
			g.numbers.add(&x, reason)
		}
		return nil
	})
	if err != nil {
		return Aggregation[S]{}, err
	}

	out := Aggregation[S]{Version: "csv-aggregate-v1", Request: q, Scope: adapt(scope), SelectedRows: selected, FilteredRows: scope.Rows - selected - nullGroups, NullGroupRows: nullGroups, Numeric: totals.summary(), TotalGroups: len(keys), Groups: []AggregateGroup{},
		Note: "Pinned file rows only. Groups and filters preserve raw text. Numeric values use plain decimal notation. Verify units and missing-value codes with the publisher."}
	if scope.Mode == "parquet" {
		out.Version = "parquet-aggregate-v1"
		out.Note = "Pinned file rows only. Groups and filters use scalar text. Null group keys are excluded. Verify units and missing-value codes with the publisher."
	}
	render := func(k string) AggregateGroup {
		g := groups[k]
		labels := []string{}
		if len(groupPos) > 0 {
			labels = strings.Split(k, "\x00")
		}
		return AggregateGroup{Key: labels, Rows: g.rows, Numeric: g.numbers.summary()}
	}
	sort.Strings(keys)
	h := sha256.New()
	encoder := json.NewEncoder(h)
	for i, k := range keys {
		if i%1024 == 0 && ctx.Err() != nil {
			return Aggregation[S]{}, ctx.Err()
		}
		if err := encoder.Encode(render(k)); err != nil {
			return Aggregation[S]{}, err
		}
	}
	out.GroupsSHA256 = hex.EncodeToString(h.Sum(nil))
	if q.Order == "rows" {
		sort.SliceStable(keys, func(i, j int) bool { return groups[keys[i]].rows > groups[keys[j]].rows })
	}
	if ctx.Err() != nil {
		return Aggregation[S]{}, ctx.Err()
	}
	for i := q.Offset; i < min(q.Offset+q.Limit, len(keys)); i++ {
		out.Groups = append(out.Groups, render(keys[i]))
	}
	if n := q.Offset + len(out.Groups); n < len(keys) {
		out.NextOffset = &n
	}
	out.ResultSHA256, err = digest(out)
	if err != nil {
		return Aggregation[S]{}, err
	}
	return out, nil
}
