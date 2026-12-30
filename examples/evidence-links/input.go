package main

import (
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/strictinput"
)

// Compare decoded strings before lowercasing search terms.
func distinct(d *strictinput.Reader, dst *[]string) func() bool {
	return d.Array(16, func() bool {
		var value string
		if !d.Text(&value)() || slices.Contains(*dst, value) {
			return false
		}
		*dst = append(*dst, value)
		return true
	})
}

func parse(raw []byte) (query, error) {
	d, ok := strictinput.NewJSON(raw)
	if !ok {
		return query{}, invalid
	}

	var q query
	var schema string
	ids := map[string]bool{}
	ok = d.Object(strictinput.Fields{
		"schema": d.Text(&schema),
		"terms":  distinct(d, &q.terms),
		"records": d.Array(128, func() bool {
			var r record
			if !d.Object(strictinput.Fields{
				"id": d.Text(&r.id), "family": d.Text(&r.family),
				"title": d.Text(&r.title), "text": d.Text(&r.text),
				"locator": d.Text(&r.locator), "access": d.Text(&r.access),
				"requires": distinct(d, &r.requires),
			}) || !r.valid() || ids[r.id] {
				return false
			}
			ids[r.id] = true
			q.records = append(q.records, r)
			return true
		}),
	})
	if !ok || schema != "link_query/v1" || len(q.terms) == 0 {
		return query{}, invalid
	}
	for i, term := range q.terms {
		if len(term) > 128 || strings.TrimSpace(term) == "" {
			return query{}, invalid
		}
		q.terms[i] = strings.ToLower(term)
	}
	return q, nil
}
