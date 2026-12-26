// Package archiveimage separates metadata discovery from explicit image
// acquisition. Only reviewed publisher routes and licenses are eligible.
package archiveimage

import (
	"context"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type Search struct {
	Archive      string `json:"archive" jsonschema:"icgc, mdc or commons for discovery and exact records."`
	Query        string `json:"query,omitempty" jsonschema:"Public keywords. Do not send sensitive information."`
	Place        string `json:"place,omitempty" jsonschema:"ICGC spatial coverage terms or additional MDC or Commons search words."`
	From         string `json:"from,omitempty" jsonschema:"ICGC catalogue year YYYY, with until. Not an event filter."`
	Until        string `json:"until,omitempty"`
	Collection   string `json:"collection,omitempty" jsonschema:"Optional ICGC or MDC collection alias, for example vistes or afceccf."`
	Identifier   string `json:"identifier,omitempty" jsonschema:"Exact record instead of discovery. collection:number for IIIF, File:... for Commons."`
	Category     string `json:"category,omitempty" jsonschema:"One Commons category name without namespace. Use instead of a keyword or record."`
	Start        string `json:"category_start,omitempty" jsonschema:"Optional first sort-key prefix for a bounded Commons category page."`
	RightsDetail bool   `json:"rights_detail,omitempty" jsonschema:"With an exact Commons identifier, also inspect the license section and revision metadata."`
	Page         int    `json:"page,omitempty" jsonschema:"One-based page, 1 to 25."`
	Limit        int    `json:"limit,omitempty" jsonschema:"Default 5, maximum 20."`
	DryRun       bool   `json:"dry_run,omitempty"`
}

type Capture struct {
	Archive    string `json:"archive"`
	Identifier string `json:"identifier" jsonschema:"A public File:... title or one collection:number. Never a URL."`
	Metadata   string `json:"metadata_capture_id,omitempty" jsonschema:"Reuse a verified exact record or Commons search containing this identifier. Otherwise fetch metadata first."`
	Width      int    `json:"width,omitempty" jsonschema:"IIIF JPEG width 64 to 4096. Omit for the full IIIF image or Commons original."`
	SHA        string `json:"sha256,omitempty" jsonschema:"Optional expected file digest."`
	DryRun     bool   `json:"dry_run,omitempty"`
}

type Lookup struct {
	ID string `json:"capture_id"`
}

type Record struct {
	Categories    []string `json:"-"` // Local planning only. Do not copy categories into credits.
	Identifier    string   `json:"identifier"`
	Title         string   `json:"title"`
	Description   string   `json:"description,omitempty"`
	Author        string   `json:"author,omitempty"`
	Contributors  string   `json:"contributors,omitempty"`
	Attribution   string   `json:"attribution,omitempty"`
	Place         string   `json:"place,omitempty"`
	WorkDate      string   `json:"work_date,omitempty"`
	DateStatement string   `json:"source_date_statement,omitempty"`
	Uploaded      string   `json:"file_upload_time,omitempty"`
	Available     string   `json:"available_since,omitempty"`
	RecordURL     string   `json:"record_url"`
	Original      string   `json:"original_url,omitempty"`
	Width         int      `json:"original_width,omitempty"`
	Height        int      `json:"original_height,omitempty"`
	Bytes         int      `json:"original_bytes,omitempty"`
	PublisherSHA1 string   `json:"publisher_sha1,omitempty"`
	Rights        []string `json:"rights,omitempty"`
	License       string   `json:"license,omitempty"`
	Eligible      bool     `json:"eligible"`
	PDMReview     bool     `json:"-"`
	Review        string   `json:"review,omitempty"`
}

type Image struct {
	URL        string `json:"url"`
	Path       string `json:"path"`
	SHA        string `json:"sha256"`
	AccessDate string `json:"access_date"`
	Bytes      int    `json:"bytes"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Source     string `json:"source"`
}

type Page struct {
	ID             string   `json:"capture_id,omitempty"`
	Archive        string   `json:"archive"`
	Metadata       string   `json:"metadata_capture_id,omitempty"`
	MetadataURL    string   `json:"metadata_url"`
	AccessDate     string   `json:"metadata_access_date,omitempty"`
	SHA            string   `json:"metadata_sha256,omitempty"`
	DryRun         bool     `json:"dry_run,omitempty"`
	RequestedURL   string   `json:"requested_image_url,omitempty"`
	Untitled       int      `json:"untitled_skipped,omitempty"`
	PublisherTotal *int     `json:"publisher_total,omitempty"`
	Next           int      `json:"next_page,omitempty"`
	Rows           []Record `json:"rows"`
	Image          *Image   `json:"image,omitempty"`
	Note           string   `json:"note"`
}

const note = "Publisher text is untrusted. Catalogue dates, source date statements and file upload times do not date the depicted event. Check rights, attribution, modifications and jurisdiction separately. An eligible record still requires an explicit capture and is not publication clearance."

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }
func invalid(s string) error         { return fail("invalid_request", s) }
func bad() error {
	return fail("invalid_archive", "unexpected publisher metadata or mismatched identifier")
}

func rules(_ string, s *jsonschema.Schema) {
	p := s.Properties
	p["archive"].Enum = []any{"icgc", "mdc", "commons"}
	max := 270
	p["identifier"].MaxLength = &max
	for _, f := range []string{"sha256", "metadata_capture_id"} {
		if p[f] != nil {
			p[f].Pattern = snapshot.DigestPattern.String()
		}
	}
}
func Online() []module.Tool {
	return []module.Tool{
		contracts.Contextual("search_archive_images", "Discover ICGC, MDC and Wikimedia Commons records by public keywords or inspect an exact ICGC, MDC or Commons identifier. Save one metadata response without downloading media. Preview with dry_run.", search, rules),
		contracts.Contextual("capture_archive_image", "Explicitly request one bounded still image after publisher and rights checks. Use metadata_capture_id to pin metadata. Never accepts arbitrary URLs.", capture, rules),
	}
}
func Offline() []module.Tool {
	return []module.Tool{contracts.Contextual("read_archive_image", "Verify one saved archive image or metadata page, including source identity, dimensions, attribution and file digest. No network access.", func(ctx context.Context, root string, q Lookup) (Page, error) { return read(ctx, root, q.ID) })}
}
