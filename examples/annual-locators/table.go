package main

import "github.com/xyzzylabs/civic-data-mcp/internal/annualtable"

type result struct {
	Schema string `json:"schema"`
	Digest string `json:"digest"`
	Rows   []row  `json:"rows"`
}

type row annualtable.Location

func project(q query) (result, bool) {
	digest, locations, err := annualtable.Locations(q.csv, q.year, q.group)
	if err != nil {
		return result{}, false
	}
	out := result{Schema: "annual_locations_result/v1", Digest: digest, Rows: make([]row, len(locations))}
	for i, r := range locations {
		out.Rows[i] = row(r)
	}
	return out, true
}
