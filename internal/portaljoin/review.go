package portaljoin

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/fieldreview"
)

type Review = fieldreview.Review

// ReviewFields preserves the profile API while keeping publisher-specific
// identifiers, cautions and constraints in the source adapters.
func ReviewFields(portal, dataset string, timeFields []string) Review {
	return adapters.ReviewFields(portal, dataset, timeFields)
}
