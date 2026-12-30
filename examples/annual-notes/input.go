package main

import "github.com/xyzzylabs/civic-data-mcp/internal/strictinput"

type query struct{ csv, year, group, note string }

func parse(raw []byte) (query, bool) {
	d, ok := strictinput.NewJSON(raw)
	if !ok {
		return query{}, false
	}
	var q query
	var schema string
	ok = d.Object(strictinput.Fields{
		"schema": d.Text(&schema), "csv": d.Text(&q.csv),
		"year": d.Text(&q.year), "group": d.Text(&q.group), "note": d.Text(&q.note),
	})
	return q, ok && schema == "annual_notes/v1"
}
