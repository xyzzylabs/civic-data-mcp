// Package adapters dispatches reviewed field rules by publisher.
// Dataset identifiers are scoped to a portal.
package adapters

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/catalonia"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/fieldreview"
)

// ReviewFields applies only the registered publisher rules. Unknown
// publishers retain their original fields. See docs/coverage-review.md.
func ReviewFields(portal, dataset string, timeFields []string) fieldreview.Review {
	r := fieldreview.New(timeFields)
	switch portal {
	case "barcelona":
		barcelona.ReviewFields(dataset, &r)
	case "generalitat", "aoc":
		catalonia.ReviewFields(portal, dataset, &r)
	}
	return r
}

func AnnualOnly(portal, dataset string) bool {
	if portal == "barcelona" {
		return barcelona.AnnualOnly(dataset)
	}
	return catalonia.AnnualOnly(portal, dataset)
}

func HistoryCaution(portal, dataset string) string {
	if portal == "barcelona" {
		return barcelona.HistoryCaution(dataset)
	}
	return catalonia.HistoryCaution(portal, dataset)
}

// DateOnly identifies a date encoded as a midnight timestamp.
func DateOnly(portal, dataset string, fields []string) bool {
	return catalonia.DateOnly(portal, dataset, fields)
}
