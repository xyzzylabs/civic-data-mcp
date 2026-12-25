// Package portals provides bounded, explicit reads from public data providers.
package portals

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Request struct {
	PreferredMunicipality string            `json:"preferred_municipality,omitempty" jsonschema:"Idescat three-part table ID only. Prefer this six-digit municipality if the municipal division is published. Otherwise allow a coarser division. Use filters.MUN for a strict match."`
	GroupBy               string            `json:"group_by,omitempty" jsonschema:"Generalitat only. Count records grouped by one exact field name. Omit columns."`
	Portal                string            `json:"portal"`
	Query                 string            `json:"query,omitempty"`
	DatasetID             string            `json:"dataset_id,omitempty"`
	ResourceID            string            `json:"resource_id,omitempty" jsonschema:"Select a resource returned by describe_portal_dataset."`
	Filters               map[string]string `json:"filters,omitempty" jsonschema:"Exact scalar matches keyed by published field or dimension. Values are strings."`
	Columns               []string          `json:"columns,omitempty"`
	Limit                 int               `json:"limit,omitempty"`
	Offset                int               `json:"offset,omitempty"`
}
type Dataset struct {
	ID        string     `json:"dataset_id"`
	Title     string     `json:"title"`
	URL       string     `json:"url,omitempty"`
	Publisher string     `json:"publisher,omitempty"`
	License   string     `json:"license,omitempty"`
	Updated   string     `json:"updated,omitempty"`
	Resources []Resource `json:"resources,omitempty"`
	Fields    []Field    `json:"fields,omitempty"`
}
type Resource struct {
	ID     string `json:"resource_id"`
	Name   string `json:"name,omitempty"`
	Format string `json:"format,omitempty"`
	Mode   string `json:"mode"`
}
type Field struct {
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Label string `json:"label,omitempty"`
}
type Result struct {
	Realtime         *RTInfo           `json:"realtime,omitempty"`
	IdescatSelection *IdescatSelection `json:"idescat_selection,omitempty"`
	MatchedRecords   *int              `json:"matched_records,omitempty" jsonschema:"For Socrata groups, the separately requested source row count."`
	Version          string            `json:"version"`
	Request          Request           `json:"request"`
	CaptureID        string            `json:"capture_id,omitempty"`
	NextOffset       *int              `json:"next_offset,omitempty"`
	Portal           string            `json:"portal"`
	Datasets         []Dataset         `json:"datasets"`
	Total            *int              `json:"total,omitempty"`
	More             bool              `json:"more"`
	Rows             []map[string]any  `json:"rows,omitempty"`
	Mode             string            `json:"mode"`
	Note             string            `json:"note,omitempty"`
	Sources          []Source          `json:"sources"`
}

// Extract distinguishes a normalized metadata record from an HTTP body.
// The containing Source identifies the original bulk catalogue receipt.
type Extract struct {
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}
type Source struct {
	FetchedAt   string   `json:"fetched_at,omitempty"`
	ResolvedURL string   `json:"resolved_url,omitempty"`
	Extract     *Extract `json:"extract,omitempty"`
	URL         string   `json:"url"`
	AccessDate  string   `json:"access_date"`
	SHA256      string   `json:"sha256"`
	Bytes       int      `json:"bytes"`
}
type Fetch func(context.Context, string) ([]byte, error)
type adapter func(context.Context, string, Request, Fetch) (Result, error)

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }
func count(n int) *int               { return &n }
