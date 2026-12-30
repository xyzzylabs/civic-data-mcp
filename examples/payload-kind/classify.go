package main

import "github.com/xyzzylabs/civic-data-mcp/internal/payloadcheck"

type result struct {
	Schema string `json:"schema"`
	Route  string `json:"route"`
}

func classify(kind string, prefix []byte) (result, bool) {
	switch kind {
	case "pdf", "zip", "csv", "station":
	default:
		return result{}, false
	}
	out := result{Schema: "payload_kind_result/v1", Route: "review"}
	if payloadcheck.PrefixMatches(kind, prefix) {
		out.Route = "accept"
	}
	return out, true
}
