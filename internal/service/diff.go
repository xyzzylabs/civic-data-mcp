package service

import "github.com/xyzzylabs/civic-data-mcp/internal/native"

type DiffRequest = native.DiffRequest
type DiffSide = native.DiffSide
type DiffExample = native.DiffExample
type RowChanges = native.RowChanges
type DiffResult = native.DiffResult

func DiffVersions(root string, q DiffRequest) (DiffResult, error) {
	return native.DiffVersions(root, q)
}
