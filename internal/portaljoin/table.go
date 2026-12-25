package portaljoin

import (
	"context"
	"io"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type TablePin = tables.TablePin
type TableInfo = tables.TableInfo

const (
	tableDir = tables.TableDir
	pinLimit = tables.PinLimit
)

func ImportTable(root, path string, in io.Reader) (TableInfo, error) {
	return tables.ImportWithDecoder(root, path, in, func(pin TablePin, id string, raw []byte) (TableInfo, error) {
		t, err := decodeTable(context.Background(), pin, id, raw)
		if err != nil {
			return TableInfo{}, err
		}
		return *t.scope.Table, nil
	})
}

func decodeTable(ctx context.Context, p TablePin, id string, b []byte) (table, error) {
	if ctx.Err() != nil {
		return table{}, ctx.Err()
	}
	result, err := portals.LocalTable(b, p.Format, p.Columns)
	if err != nil {
		return table{}, err
	}
	if result.Mode != p.Format {
		return table{}, invalid("file content does not match the pinned format")
	}
	if len(result.Rows) == 0 {
		return table{}, invalid("table has no records")
	}
	if ctx.Err() != nil {
		return table{}, ctx.Err()
	}
	info := TableInfo{ID: id, Pin: p, Rows: len(result.Rows), Bytes: len(b), Note: result.Note}
	scope := fileScope(info)
	result.Request = scope.Query
	return table{scope: scope, fields: outputFields(result), rows: result.Rows}, nil
}

func fileScope(info TableInfo) Scope {
	p := info.Pin
	query := portals.Request{Portal: "file", DatasetID: p.DatasetID, Columns: p.Columns}
	return Scope{Portal: "file", DatasetID: p.DatasetID, Title: p.DatasetID, Mode: p.Format, Query: query, Pages: []PageInfo{}, Rows: info.Rows, Complete: true, Table: &info}
}

func readTable(ctx context.Context, root, id string) (table, error) {
	p, err := tables.ReadPin(root, id)
	if err != nil {
		return table{}, err
	}
	if p.Format == "parquet" {
		return readParquet(ctx, root, Input{TableID: id})
	}
	p, data, err := tables.Materialize(root, id)
	if err != nil {
		return table{}, err
	}
	return decodeTable(ctx, p, id, data)
}

// Files are concatenated in caller order. Identical bytes are rejected,
// but only the publisher or operator can establish disjoint source rows.
func loadInput(ctx context.Context, root, id string, parts, ids []string, budget *int) (table, error) {
	if id == "" && len(parts) == 0 {
		return load(ctx, root, ids, budget)
	}
	if len(ids) > 0 || id != "" && len(parts) > 0 {
		return table{}, invalid("choose only one of table_id, table_ids or capture_ids")
	}
	if id != "" {
		return readTable(ctx, root, id)
	}
	if len(parts) < 2 || len(parts) > 16 {
		return table{}, invalid("table_ids requires 2 to 16 partitions")
	}
	p, err := tables.ReadPin(root, parts[0])
	if err != nil {
		return table{}, err
	}
	if p.Format == "parquet" {
		return readParquet(ctx, root, Input{TableIDs: parts})
	}
	var merged table
	var first TablePin
	seen := map[string]bool{}
	size := 0
	for i, key := range parts {
		if slices.Contains(parts[:i], key) {
			return table{}, invalid("repeated table partition")
		}
		part, err := readTable(ctx, root, key)
		if err != nil {
			return table{}, err
		}
		info := *part.scope.Table
		p := info.Pin
		if i == 0 {
			first = p
			merged.scope = part.scope
			merged.scope.Table = nil
			merged.fields = part.fields
		} else if seen[p.SHA256] || p.DatasetID != first.DatasetID || p.AccessDate != first.AccessDate || p.Format != first.Format || !slices.Equal(p.Columns, first.Columns) || !slices.Equal(merged.fields, part.fields) {
			return table{}, fail("incompatible_tables", "use distinct file partitions of one dataset, date, format and schema")
		}
		seen[p.SHA256] = true
		size += info.Bytes
		n := len(merged.rows) + len(part.rows)
		if n > 500000 || n*len(merged.fields) > 4000000 || size > 192<<20 {
			return table{}, fail("budget_exceeded", "partitioned input exceeds row, cell or byte budget")
		}
		merged.scope.Tables = append(merged.scope.Tables, info)
		merged.rows = append(merged.rows, part.rows...)
	}
	merged.scope.Rows = len(merged.rows)
	return merged, nil
}
func (in Input) files() []string {
	if in.SnapshotID != "" {
		return []string{in.SnapshotID}
	}
	if in.TableID != "" {
		return []string{in.TableID}
	}
	return in.TableIDs
}
