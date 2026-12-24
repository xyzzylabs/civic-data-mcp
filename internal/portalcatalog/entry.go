// Package portalcatalog indexes bounded observations of public data routes.
package portalcatalog

import "github.com/xyzzylabs/civic-data-mcp/internal/portals"

type Entry struct {
	Realtime   *portals.RTInfo `json:"realtime,omitempty"`
	AccessDate string          `json:"access_date,omitempty"`
	SnapshotID string          `json:"snapshot_id,omitempty"`
	TableID    string          `json:"table_id,omitempty"`

	Modes         []string          `json:"modes"`
	SampleMode    string            `json:"sample_mode,omitempty"`
	ResourceID    string            `json:"resource_id,omitempty"`
	ProfileSource string            `json:"profile_source,omitempty"`
	Portal        string            `json:"portal"`
	DatasetID     string            `json:"dataset_id"`
	Title         string            `json:"title"`
	URL           string            `json:"url"`
	Route         string            `json:"route"`
	Status        string            `json:"status"`
	CaptureID     string            `json:"capture_id,omitempty"`
	Rows          int               `json:"rows"`
	More          bool              `json:"more"`
	Profile       *Fields           `json:"profile,omitempty"`
	Attempts      []portals.Attempt `json:"attempts"`
}
