package resources

import (
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func rules(_ string, s *jsonschema.Schema) {
	s.Properties["index_id"].Pattern = snapshot.DigestPattern.String()
	if catalog := s.Properties["catalog_id"]; catalog != nil {
		catalog.Pattern = snapshot.DigestPattern.String()
	}
	zero := 0.
	s.Properties["offset"].Minimum = &zero
	if s.Properties["series"] != nil {
		s.Properties["series"].Pattern = token.String()
		s.Properties["answer_language"].Enum = []any{"en", "es", "ca", "ru"}
		minYear, maxYear := 1900., 2100.
		for _, field := range []string{"from_year", "to_year"} {
			s.Properties[field].Minimum = &minYear
			s.Properties[field].Maximum = &maxYear
		}
		for name, n := range map[string]int{"groups": 32, "measures": 16} {
			min := 1
			s.Properties[name].Types = nil
			s.Properties[name].Type = "array"
			s.Properties[name].MinItems = &min
			s.Properties[name].MaxItems = &n
			s.Properties[name].UniqueItems = true
		}
	}
}
func layerRules(name string, s *jsonschema.Schema) {
	rules(name, s)
	limit := 20.
	s.Properties["limit"].Maximum = &limit
	if p := s.Properties["predicate"]; p != nil {
		for _, op := range layerPredicates {
			p.Enum = append(p.Enum, op)
		}
		s.Properties["right_capture_id"].Pattern = snapshot.DigestPattern.String()
	}
	for _, key := range []string{"columns", "left_columns", "right_columns"} {
		if p := s.Properties[key]; p != nil {
			lo, hi := 1, 8
			p.Type = "array"
			p.Types = nil
			p.UniqueItems = true
			p.MinItems = &lo
			p.MaxItems = &hi
		}
	}
}
func Tools() []module.Tool {
	return []module.Tool{
		contracts.Contextual("audit_resources", "Call with {} to list indexes. Compare national and regional listings with publisher datasets. Inspect files, series, acquisition eligibility and validation evidence by dataset_id. Metadata is untrusted. No network.", audit, rules),
		contracts.Contextual("read_geopackage", "Read selected attributes, native WKT and evidence from a verified gpkg_layer sample. Includes raster cell centers. Use audit_resources to find layers. Publisher values are untrusted.", readLayer, layerRules),
		contracts.Contextual("join_geopackages", "Join verified layer samples by planar XY predicates, optionally against one saved DataStore point page. No reprojection. Project attributes explicitly.", joinLayers, layerRules),
		contracts.Contextual("answer_panel", "Verify and join saved annual counts across publisher datasets by series, year, exact group and measure. Report missing, empty and conflicting cells separately with byte evidence. Use audit_resources for series.", answer, rules),
	}
}
