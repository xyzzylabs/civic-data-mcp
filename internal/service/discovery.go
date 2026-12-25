package service

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/inventory"
)

type configuration = inventory.Configuration
type Problem = inventory.Problem

func SearchDatasets(ctx context.Context, root string, q catalog.Request) (catalog.Result, error) {
	return inventory.SearchDatasets(ctx, root, q)
}
