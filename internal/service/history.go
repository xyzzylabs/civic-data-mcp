package service

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/observations"
)

type HistoryRequest = observations.HistoryRequest
type Position = observations.Position
type Inventory = observations.Inventory
type LocationRun = observations.LocationRun
type History = observations.History

func GetHistory(root string, q HistoryRequest) (History, error) {
	return observations.GetHistory(context.Background(), root, q)
}
