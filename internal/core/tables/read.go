package tables

import (
	"context"
	"slices"
	"strings"
)

type ReadRequest struct {
	TableID string   `json:"table_id" jsonschema:"One verified local CSV or flat Parquet table ID."`
	Columns []string `json:"columns,omitempty" jsonschema:"Up to 64 distinct visible column names. Omit for all visible fields."`
	Offset  int      `json:"offset,omitempty" jsonschema:"Zero-based start in the original file order."`
	Limit   int      `json:"limit,omitempty" jsonschema:"One to 20 rows per page. Defaults to 10."`
}

type ReadResult struct {
	Version      string           `json:"version"`
	TableID      string           `json:"table_id"`
	Pin          TablePin         `json:"pin"`
	TotalRows    int              `json:"total_rows"`
	Columns      []string         `json:"columns"`
	Rows         []map[string]any `json:"rows" jsonschema:"Values are untrusted publisher text or null for a missing Parquet cell."`
	Offset       int              `json:"offset"`
	Limit        int              `json:"limit"`
	NextOffset   *int             `json:"next_offset,omitempty"`
	Note         string           `json:"note,omitempty"`
	ResultSHA256 string           `json:"result_sha256,omitempty"`
}

// Read retains only the selected page, but validates the entire file even if
// the page is empty. Column projection cannot exceed the operator's pin.
func Read(ctx context.Context, root string, q ReadRequest) (ReadResult, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	if q.Offset < 0 || q.Offset > maxCSVFileRows || q.Limit < 1 || q.Limit > 20 || len(q.Columns) > 64 {
		return ReadResult{}, invalid("expected up to 64 columns, a nonnegative offset up to 5000000 and a limit of 1 to 20")
	}
	out := ReadResult{Version: "table-page-v1", TableID: q.TableID, Offset: q.Offset, Limit: q.Limit, Rows: []map[string]any{}}
	var positions []int
	index, size := 0, 0
	scope, err := Scan(ctx, root, q.TableID, nil, func(names, row []string) error {
		if positions == nil {
			columns := q.Columns
			if len(columns) == 0 {
				columns = names
			}
			out.Columns = slices.Clone(columns)
			var err error
			positions, err = Positions(names, columns)
			if err != nil {
				return err
			}
		}
		index++
		if index <= q.Offset || len(out.Rows) == q.Limit {
			return nil
		}
		rec := make(map[string]any, len(positions))
		for i, j := range positions {
			size += len(row[j]) + len(out.Columns[i])
			if size > outputLimit {
				return fail("budget_exceeded", "page exceeds 512 KiB. Select fewer fields or rows")
			}
			rec[out.Columns[i]] = Cell(strings.Clone(row[j]))
		}
		out.Rows = append(out.Rows, rec)
		return nil
	})
	if err != nil {
		return ReadResult{}, err
	}
	out.Pin, out.Note, out.TotalRows = scope.Table.Pin, scope.Table.Note, scope.Rows
	if n := q.Offset + len(out.Rows); n < scope.Rows {
		out.NextOffset = &n
	}
	out.ResultSHA256, err = digest(out)
	if err != nil {
		return ReadResult{}, err
	}
	return out, nil
}
