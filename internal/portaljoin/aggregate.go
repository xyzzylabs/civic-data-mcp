package portaljoin

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/tables"
)

type AggregateRequest = tables.AggregateRequest
type DecimalStats = tables.DecimalStats
type AggregateGroup = tables.AggregateGroup
type AggregateResult = tables.Aggregation[Scope]

const aggregateGroups = tables.MaxGroups

func Aggregate(ctx context.Context, root string, q AggregateRequest) (AggregateResult, error) {
	return tables.AggregateWithScope(ctx, root, q, streamScope)
}
