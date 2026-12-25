package portaljoin

import (
	"context"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

const parquetNull = tables.Null

func streamCell(s string) any { return tables.Cell(s) }

// Materialized readers share the exact same decoder and projection as the
// streaming paths. Cap expanded data as well as compressed file sizes.
func readParquet(ctx context.Context, root string, in Input) (table, error) {
	var t table
	textBytes := 0
	scope, err := scanCSV(ctx, root, in, func(names, values []string) error {
		if len(t.fields) == 0 {
			for _, name := range names {
				t.fields = append(t.fields, Field{Name: name, Type: "text"})
			}
			slices.SortFunc(t.fields, func(a, b Field) int { return strings.Compare(a.Name, b.Name) })
		}
		if len(t.rows) >= 500000 || (len(t.rows)+1)*len(names) > 4000000 {
			return fail("budget_exceeded", "materialized Parquet exceeds 500000 rows or four million visible cells")
		}
		row := make(Row, len(names))
		for j, name := range names {
			textBytes += len(values[j])
			if textBytes > 192<<20 {
				return fail("budget_exceeded", "materialized Parquet exceeds 192 MiB of text")
			}
			row[name] = streamCell(values[j])
		}
		t.rows = append(t.rows, row)
		return nil
	})
	if err != nil {
		return table{}, err
	}
	n := 0
	if scope.Table != nil {
		n = scope.Table.Bytes
	}
	for _, info := range scope.Tables {
		n += info.Bytes
	}
	if n > 192<<20 {
		return table{}, fail("budget_exceeded", "materialized Parquet input exceeds 192 MiB")
	}
	t.scope = scope
	return t, nil
}
