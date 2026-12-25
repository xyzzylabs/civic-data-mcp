package portaljoin

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

type ColumnarReceipt = tables.ColumnarReceipt

func ExportParquet(ctx context.Context, root, id, destination string) (ColumnarReceipt, error) {
	return tables.ExportParquet(ctx, root, id, destination)
}
