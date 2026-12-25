package main

import (
	"context"

	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

type municipality struct {
	City     string   `json:"city"`
	Name     string   `json:"name"`
	Code     string   `json:"municipality_code"`
	Timezone string   `json:"timezone"`
	Keys     []string `json:"source_keys"`
	SHA256   string   `json:"pack_sha256"`
}

type directory struct {
	Municipalities []municipality `json:"municipalities"`
}

// A municipality is listed only if its pack was explicitly selected.
// Provincial prefixes identify Catalonia. Barcelona has its own directory entry.
func municipalities(lib []regions.Pack, raw [][]byte) func(context.Context, string, struct{}) (directory, error) {
	return func(ctx context.Context, _ string, _ struct{}) (directory, error) {
		out := directory{Municipalities: []municipality{}}
		for i, p := range lib {
			if err := ctx.Err(); err != nil {
				return directory{}, err
			}
			if p.City == "barcelona" || len(p.Code) != 5 || p.Code == "08019" {
				continue
			}
			switch p.Code[:2] {
			case "08", "17", "25", "43":
			default:
				continue
			}
			m := municipality{City: p.City, Name: p.Name, Code: p.Code, Timezone: p.Timezone, SHA256: snapshot.Hash(raw[i])}
			if m.Name == "" {
				m.Name = strings.ReplaceAll(p.City, "-", " ")
			}
			for _, s := range p.Sources {
				m.Keys = append(m.Keys, s.Key)
			}
			out.Municipalities = append(out.Municipalities, m)
		}
		return out, nil
	}
}
