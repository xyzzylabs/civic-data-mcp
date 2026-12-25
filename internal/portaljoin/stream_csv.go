package portaljoin

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

// Preserve the richer portal schema and its field order when a table
// is consumed by a join or the original aggregate tool.
func streamScope(s tables.Scope) Scope {
	var info TableInfo
	if s.Table != nil {
		info = *s.Table
	} else {
		info = s.Tables[0]
	}
	scope := fileScope(info)
	scope.Table = s.Table
	scope.Tables = s.Tables
	scope.Rows = s.Rows
	return scope
}

func scanCSV(ctx context.Context, root string, in Input, visit func(fields, row []string) error) (Scope, error) {
	if len(in.CaptureIDs) != 0 || in.FullCube || in.SampleID != "" || in.SnapshotID != "" {
		return Scope{}, invalid("supply one table_id or 2 to 16 ordered table_ids")
	}
	scope, err := tables.Scan(ctx, root, in.TableID, in.TableIDs, visit)
	if err != nil {
		return Scope{}, err
	}
	return streamScope(scope), nil
}

func csvPositions(fields, names []string) ([]int, error) { return tables.Positions(fields, names) }
