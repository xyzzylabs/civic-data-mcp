package portaljoin

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
)

// Bind once on the first nonempty record. The scan always presents later
// partitions in the same column order, including for reordered headers.
func csvPositions(fields, names []string) ([]int, error) {
	pos := make([]int, len(names))
	for i, k := range names {
		pos[i] = slices.Index(fields, k)
		if pos[i] < 0 || strings.TrimSpace(k) == "" || slices.Contains(names[:i], k) {
			return nil, invalid("unknown or repeated table column")
		}
	}
	return pos, nil
}

func csvValues(names []string, positions []int, row []string) Row {
	if len(names) == 0 {
		return nil
	}
	values := make(Row, len(names))
	for i, j := range positions {
		values[names[i]] = streamCell(strings.Clone(row[j]))
	}
	return values
}

// Streaming keys use text. A NUL cannot occur in a valid text value, so the separator is unambiguous. Match the JSON size checks in Side.key.
func csvEqualityKey(row []string, pos []int) (string, string) {
	var parts [4]string
	for i, j := range pos {
		s := row[j]
		if s == parquetNull || strings.TrimSpace(s) == "" {
			return "", "missing_key"
		}
		if len(s) > 510 {
			return "", "invalid_key"
		}
		if len(s) > 85 {
			raw, _ := json.Marshal(s)
			if len(raw) > 512 {
				return "", "invalid_key"
			}
		}
		parts[i] = s
	}
	return strings.Join(parts[:len(pos)], "\x00"), ""
}

type csvGroup struct {
	count, seen int
	// Bounded right projection for CLI exports or small lookup tables.
	records []csvRecord
}

type csvRecord struct {
	offset int
	values Row
}

func scanEquality(ctx context.Context, root string, in Input, side *Side, visit func(string, int, []int, []string) error) error {
	if len(in.Columns) > 8 {
		return invalid("project up to eight columns per side")
	}
	var keys, cols []int
	var err error
	offset := 0
	side.Excluded = map[string]int{}
	side.Scope, err = scanCSV(ctx, root, in, func(fields, row []string) error {
		if keys == nil {
			if keys, err = csvPositions(fields, in.MatchFields); err != nil {
				return err
			}
			if cols, err = csvPositions(fields, in.Columns); err != nil {
				return err
			}
		}
		i := offset
		offset++
		k, why := csvEqualityKey(row, keys)
		if why != "" {
			side.Excluded[why]++
			return nil
		}
		side.EligibleRows++
		return visit(k, i, cols, row)
	})
	return err
}

// Count runs without constructing a Cartesian product. A page needs at
// most 20 right records. When the right projection exceeds the small
// index budget, recover those records by ordinal in a final verified scan.
// Exports instead keep a bounded right projection and stream the left.
func streamEquality(ctx context.Context, root string, q Request, emit func(Match) error) (Result, bool, error) {
	if q.Grain != "" || q.SameMunicipality || q.PairRadiusM != 0 || q.SpatialPredicate != "" || len(q.Left.MatchFields) == 0 {
		return Result{}, false, nil
	}
	for _, in := range []Input{q.Left, q.Right} {
		if in.FullCube || in.SampleID != "" || in.SnapshotID != "" || len(in.CaptureIDs) != 0 || len(in.files()) == 0 {
			return Result{}, false, nil
		}
		pin, err := readTablePin(root, in.files()[0])
		if err != nil {
			return Result{}, true, err
		}
		if !pin.streamable() {
			return Result{}, false, nil
		}
	}
	out, err := csvEquality(ctx, root, q, emit)
	return out, true, err
}

func csvEquality(ctx context.Context, root string, q Request, emit func(Match) error) (Result, error) {
	out := Result{Version: bulkVersion, Request: q, Matches: []Match{}, Note: bulkNote, Execution: &Stats{Strategy: "hash"}}
	groups := map[string]*csvGroup{}
	keyBytes, indexBytes := 0, 0
	// Estimate the cost of retaining offsets plus the projected map. Discard
	// the optional index once for large tables. Counts remain exact.
	indexed := true
	const previewIndex = 8 << 20
	err := scanEquality(ctx, root, q.Right, &out.Right, func(k string, i int, cols []int, row []string) error {
		g := groups[k]
		if g == nil {
			keyBytes += len(k)
			if len(groups) >= 1000000 || keyBytes > 96<<20 {
				return fail("budget_exceeded", "right side exceeds one million distinct keys or 96 MiB of keys")
			}
			g = &csvGroup{}
			groups[strings.Clone(k)] = g
		}
		g.count++
		if indexed {
			indexBytes += 32
			if len(cols) > 0 {
				indexBytes += 384
			}
			for _, j := range cols {
				indexBytes += len(row[j])
			}
			if emit == nil && indexBytes > previewIndex {
				indexed = false
				for _, v := range groups {
					v.records = nil
				}
				return nil
			}
			if indexBytes > 256<<20 {
				return fail("budget_exceeded", "right export index exceeds 256 MiB. Reduce the projection or partition the input")
			}
			g.records = append(g.records, csvRecord{i, csvValues(q.Right.Columns, cols, row)})
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	out.Execution.KeyGroups = len(groups)
	type wanted struct {
		group   *csvGroup
		ordinal int
	}
	page := map[wanted][]int{}
	err = scanEquality(ctx, root, q.Left, &out.Left, func(k string, i int, cols []int, row []string) error {
		g := groups[k]
		if g == nil {
			return nil
		}
		g.seen++
		skip := 0
		if q.UniquePairs {
			skip = g.seen
		}
		n := g.count - skip
		if n == 0 {
			return nil
		}
		if n < 0 || out.TotalPairs > math.MaxInt-n {
			return fail("budget_exceeded", "pair count exceeds platform integer range")
		}
		if g.seen == 1 {
			out.Right.MatchedRows += n
		}
		out.Left.MatchedRows++
		before := out.TotalPairs
		out.TotalPairs += n
		start, end := 0, n
		if emit == nil {
			start = max(0, q.Offset-before)
			end = min(n, q.Offset-before+q.Limit)
		}
		if start >= end {
			return nil
		}
		values := csvValues(q.Left.Columns, cols, row)
		for j := start; j < end; j++ {
			m := Match{LeftOffset: i, LeftValues: values}
			if indexed {
				if j%1024 == 0 && ctx.Err() != nil {
					return ctx.Err()
				}
				right := g.records[j+skip]
				m.RightOffset, m.RightValues = right.offset, right.values
				if emit != nil {
					if err := emit(m); err != nil {
						return err
					}
				}
			} else {
				target := wanted{g, j + skip}
				page[target] = append(page[target], len(out.Matches))
			}
			if before+j >= q.Offset && before+j-q.Offset < q.Limit {
				out.Matches = append(out.Matches, m)
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	if len(page) > 0 {
		for target := range page {
			target.group.seen = 0
		}
		var again Side
		err = scanEquality(ctx, root, q.Right, &again, func(k string, i int, cols []int, row []string) error {
			g := groups[k]
			if g == nil {
				return fail("digest_mismatch", "right table changed during join")
			}
			if len(page) == 0 || g.seen >= g.count {
				return nil
			}
			target := wanted{g, g.seen}
			g.seen++
			for _, pos := range page[target] {
				out.Matches[pos].RightOffset = i
				out.Matches[pos].RightValues = csvValues(q.Right.Columns, cols, row)
			}
			delete(page, target)
			return nil
		})
		if err != nil {
			return Result{}, err
		}
		if len(page) > 0 {
			return Result{}, fail("digest_mismatch", "could not replay the selected page")
		}
	}
	return finishJoin(&out, emit)
}
