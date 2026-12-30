package main

import "github.com/xyzzylabs/civic-data-mcp/internal/strictinput"

type resource struct {
	id, name, format, url string
}

func parse(raw []byte) ([]resource, bool) {
	d, ok := strictinput.NewJSON(raw)
	if !ok {
		return nil, false
	}

	var resources []resource
	var schema string
	ok = d.Object(strictinput.Fields{
		"schema": d.Text(&schema),
		"resources": d.Array(1024, func() bool {
			var r resource
			if !d.Object(strictinput.Fields{
				"id":     d.Text(&r.id),
				"name":   d.Text(&r.name),
				"format": d.Text(&r.format),
				"url":    d.Text(&r.url),
			}) {
				return false
			}
			resources = append(resources, r)
			return true
		}),
	})
	return resources, ok && schema == "resource_inventory/v1"
}
