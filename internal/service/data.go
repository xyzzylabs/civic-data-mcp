package service

import "github.com/xyzzylabs/civic-data-mcp/internal/native"

type DatasetRequest native.DatasetRequest
type Description = native.Description
type DataRequest = native.DataRequest
type GroupCount = native.GroupCount
type DataPage = native.DataPage

func DescribeDataset(root string, q DatasetRequest) (Description, error) {
	return native.DescribeDataset(root, native.DatasetRequest(q))
}

func QueryData(root string, q DataRequest) (DataPage, error) {
	return native.QueryData(root, q)
}
