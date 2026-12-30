package main

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/annualtable"
	"github.com/xyzzylabs/civic-data-mcp/internal/strictinput"
)

type query struct {
	csv       string
	selection annualtable.Selection
}

func parse(raw []byte) (query, bool) {
	d, ok := strictinput.NewJSON(raw)
	if !ok {
		return query{}, false
	}
	var q query
	var schema string
	cols := &q.selection
	ok = d.Object(strictinput.Fields{
		"schema": d.Text(&schema), "csv": d.Text(&q.csv),
		"year": d.Text(&cols.Year), "group": d.Text(&cols.Group),
		"metric": d.Text(&cols.Metric), "value": d.Text(&cols.Value),
		"select": d.Array(annualtable.MaxMetrics, func() bool {
			var name string
			if !d.Text(&name)() {
				return false
			}
			cols.Select = append(cols.Select, name)
			return true
		}),
	})
	return q, ok && schema == "annual_panel/v1"
}
