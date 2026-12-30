package main

import "github.com/xyzzylabs/civic-data-mcp/internal/strictinput"

type entry struct{ id, url string }

func parse(raw []byte) ([]entry, bool) {
	d, ok := strictinput.NewJSON(raw)
	if !ok {
		return nil, false
	}

	var entries []entry
	var schema string
	ok = d.Object(strictinput.Fields{
		"schema": d.Text(&schema),
		"entries": d.Array(2048, func() bool {
			var e entry
			if !d.Object(strictinput.Fields{
				"id":  d.Text(&e.id),
				"url": d.Text(&e.url),
			}) {
				return false
			}
			entries = append(entries, e)
			return true
		}),
	})
	return entries, ok && schema == "request_identity/v1"
}
