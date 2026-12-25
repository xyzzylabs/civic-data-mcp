// Package contracts applies the common offline request limits to both
// standalone providers and the full CLI and MCP registry.
package contracts

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type Refine func(string, *jsonschema.Schema)

const StringLimit = 160

func Tool[In, Out any](name, desc string, run func(string, In) (Out, error), rules ...Refine) module.Tool {
	return Contextual(name, desc, func(_ context.Context, root string, q In) (Out, error) { return run(root, q) }, rules...)
}

func Contextual[In, Out any](name, desc string, run func(context.Context, string, In) (Out, error), rules ...Refine) module.Tool {
	c := module.Contract{Refine: func(in *jsonschema.Schema) {
		limit := StringLimit
		for _, p := range in.Properties {
			if p.Type == "string" {
				p.MaxLength = &limit
			}
		}
		if p := in.Properties["grain"]; p != nil {
			p.Enum = []any{"hour"}
			if name == "plan_query" {
				p.Enum = []any{"hour", "day", "month", "year", "snapshot"}
			}
		}
		for _, name := range []string{"snapshot_id", "before_snapshot_id", "after_snapshot_id", "district_snapshot_id", "status_snapshot_id", "noise_snapshot_id", "equipment_snapshot_id", "info_snapshot_id", "weather_snapshot_id", "bike_snapshot_id", "metadata_snapshot_id", "geometry_snapshot_id", "inventory_snapshot_id", "profile_snapshot_id"} {
			if p := in.Properties[name]; p != nil {
				p.Pattern = "^[0-9a-f]{64}$"
			}
		}
		if p := in.Properties["limit"]; p != nil {
			min, max := 1.0, 20.0
			if name == "get_geojson" {
				max = 100
			}
			p.Minimum = &min
			p.Maximum = &max
		}
		if p := in.Properties["language"]; p != nil {
			p.Enum = []any{"en", "es", "ca"}
			if name == "plan_query" || name == "search_datasets" {
				p.Enum = append(p.Enum, "ru")
			}
		}
		if p := in.Properties["evidence_id"]; p != nil {
			n := 2048
			p.MaxLength = &n
		}
		if p := in.Properties["capture_id"]; p != nil {
			p.Pattern = "^[0-9a-f]{64}$"
		}
		if p := in.Properties["pair_radius_m"]; p != nil {
			min, max := 1.0, 10000.0
			p.Minimum, p.Maximum = &min, &max
		}

		for _, rule := range rules {
			rule(name, in)
		}
	}}
	if name == "get_geojson" || name == "plan_query" || name == "join_sources" {
		c.Check = func(obj map[string]any) error {
			_, lat := obj["lat"]
			_, lon := obj["lon"]
			_, radius := obj["radius_m"]
			if lat != lon || (lat && !radius) || (name != "plan_query" && radius != lat) {

				return &snapshot.Error{Code: "invalid_request", Message: "a coordinate circle requires lat, lon and radius_m"}
			}
			return nil
		}
	}
	return module.WithContract(name, desc, run, c)
}
