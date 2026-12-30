package main

import "github.com/xyzzylabs/civic-data-mcp/internal/annualtable"

type result struct {
	Schema string             `json:"schema"`
	Rows   []annualtable.Note `json:"rows"`
}

func project(q query) (result, bool) {
	rows, err := annualtable.Notes(q.csv, q.year, q.group, q.note)
	return result{Schema: "note_rows/v1", Rows: rows}, err == nil
}
