package main

import (
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/strictinput"
)

func parse(raw []byte) (query, error) {
	d, ok := strictinput.NewJSON(raw)
	if !ok {
		return query{}, invalid
	}

	var q query
	var schema string
	terms, ids := map[string]bool{}, map[string]bool{}
	ok = d.Object(strictinput.Fields{
		"schema": d.Text(&schema),
		"terms": d.Array(16, func() bool {
			var term string
			if !d.Text(&term)() || len(term) > 128 || strings.TrimSpace(term) == "" {
				return false
			}
			if terms[term] {
				return false
			}
			terms[term] = true
			q.terms = append(q.terms, strings.ToLower(term))
			return true
		}),
		"records": d.Array(128, func() bool {
			var r record
			if !d.Object(strictinput.Fields{
				"id": d.Text(&r.id), "title": d.Text(&r.title), "text": d.Text(&r.text),
				"family": d.Text(&r.family), "measure": d.Text(&r.measure),
				"locator": d.Text(&r.locator), "access": d.Text(&r.access),
			}) || !r.valid() || ids[r.id] {
				return false
			}
			ids[r.id] = true
			q.records = append(q.records, r)
			return true
		}),
	})
	if !ok || schema != "lead_query/v1" || len(q.terms) == 0 {
		return query{}, invalid
	}
	return q, nil
}
