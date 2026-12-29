// Compare two caller-selected digest pairs without opening either source.
package main

import (
	"errors"
	"regexp"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

var (
	validID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")
	invalid = errors.New("invalid source comparison")
)

type digests map[string]string

func (d digests) valid() bool {
	return len(d) == 2 && snapshot.DigestPattern.MatchString(d["content"]) &&
		snapshot.DigestPattern.MatchString(d["credit"])
}

type observation struct {
	Schema   string   `json:"schema"`
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Coverage string   `json:"coverage"`
	Changes  []string `json:"changes"`
}

func compare(id, coverage string, before, after digests) (observation, error) {
	if !validID.MatchString(id) || (coverage != "complete" && coverage != "incomplete") ||
		!before.valid() || !after.valid() {
		return observation{}, invalid
	}
	out := observation{Schema: "source_change/v1", ID: id, Kind: "data", Coverage: coverage, Changes: []string{}}
	if coverage == "complete" {
		for _, field := range []string{"content", "credit"} {
			if before[field] != after[field] {
				out.Changes = append(out.Changes, field)
			}
		}
	}
	return out, nil
}
