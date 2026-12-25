package tabular

import "github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"

// EditionYear returns a publisher edition constraint, if available.
// Avoid guessing the year from an input filename or an access date.
func EditionYear(m snapshot.Manifest) string {
	e, ok := editions[m.Input.File]
	if !ok || m.Profile != nil || m.DatasetID != e.id || m.Transform != Version {
		return ""
	}
	return e.year
}
