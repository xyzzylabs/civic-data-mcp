package main

import "github.com/xyzzylabs/civic-data-mcp/internal/annualtable"

type result struct {
	Schema string              `json:"schema"`
	Rows   []annualtable.Count `json:"rows"`
}

func project(q query) (result, bool) {
	rows, err := annualtable.Counts(q.csv, q.year, q.group, q.count)
	return result{Schema: "annual_rows/v1", Rows: rows}, err == nil
}
