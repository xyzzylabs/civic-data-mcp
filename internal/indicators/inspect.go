package indicators

import (
	"context"
	"slices"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type InspectQuery struct {
	CatalogID string `json:"catalog_id,omitempty" jsonschema:"Defaults to the only saved portal catalog."`
	CaptureID string `json:"capture_id,omitempty" jsonschema:"Capture ID from a sampled catalog entry. Use exactly one of capture_id and source_id."`
	SourceID  string `json:"source_id,omitempty" jsonschema:"Catalog source_id from semantic_catalog. Must belong to this exact saved catalog."`
	Offset    int    `json:"offset,omitempty" jsonschema:"Zero-based index within the local file, cube query or saved response page."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Maximum rows or cells to profile. Default 100, maximum 1000."`
	GroupBy   string `json:"group_by,omitempty" jsonschema:"Optional auto, time, municipality, geometry or exact Idescat category field returned in group_options. Maximum 100 groups."`
}

type Inspection struct {
	Spacing         *portaljoin.Spacing       `json:"observed_spacing,omitempty" jsonschema:"Gaps across all distinct sample times before bucketing. No guarantee of reporting frequency or completeness."`
	ResolvedCapture string                    `json:"resolved_capture_id,omitempty" jsonschema:"Capture corresponding to the requested source_id."`
	ResolvedGroup   string                    `json:"resolved_group_by,omitempty" jsonschema:"Group chosen for group_by auto. Absent when no eligible split exists."`
	Version         string                    `json:"version"`
	Request         InspectQuery              `json:"request"`
	Portal          string                    `json:"portal"`
	DatasetID       string                    `json:"dataset_id"`
	Title           string                    `json:"title"`
	Mode            string                    `json:"mode"`
	Scope           string                    `json:"scope"`
	CapturedRows    int                       `json:"captured_page_rows"`
	CapturedOffset  int                       `json:"captured_page_offset"`
	CapturedMore    bool                      `json:"captured_page_more"`
	CapturedFilters int                       `json:"captured_filter_count"`
	Available       int                       `json:"available_rows"`
	Rows            int                       `json:"rows"`
	Next            *int                      `json:"next_offset,omitempty"`
	Territory       *portals.IdescatSelection `json:"idescat_selection,omitempty"`
	Profile         portalcatalog.Fields      `json:"profile"`
	Geometry        map[string]int            `json:"geometry_types,omitempty"`
	GroupOptions    []string                  `json:"group_options"`
	Measures        []InspectMeasure          `json:"measures"`
	Groups          []InspectGroup            `json:"groups,omitempty"`
	Sources         []portals.Source          `json:"sources"`
	Note            string                    `json:"note"`
	Digest          string                    `json:"result_sha256,omitempty"`
}

func InspectTool() module.Tool {
	return contracts.Contextual("inspect_sample", "Verify a catalog capture offline and profile a local slice. Inspect stored file and Idescat rows beyond the preview. API responses stay page-bound. Return coverage and aggregate counts without raw records.", inspectSample, func(_ string, in *jsonschema.Schema) {
		for _, key := range []string{"catalog_id", "capture_id", "source_id"} {
			in.Properties[key].Pattern = snapshot.DigestPattern.String()
		}
		in.OneOf = []*jsonschema.Schema{{Required: []string{"capture_id"}}, {Required: []string{"source_id"}}}
		zero, high, limit := 0., 99999., 1000.
		in.Properties["offset"].Minimum = &zero
		in.Properties["offset"].Maximum = &high
		in.Properties["limit"].Maximum = &limit
	})
}

func inspectSample(ctx context.Context, root string, q InspectQuery) (Inspection, error) {
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.Offset < 0 || q.Offset >= 100000 || q.Limit < 1 || q.Limit > 1000 || (q.CaptureID == "") == (q.SourceID == "") || !snapshot.DigestPattern.MatchString(q.CaptureID+q.SourceID) {
		return Inspection{}, invalid("expected exactly one capture_id or source_id, offset from 0 to 99999 and limit from 1 to 1000")
	}
	if q.CatalogID == "" {
		ids, err := localIDs(root, "portal-catalogs", ".json", findEntryLimit)
		if err != nil {
			return Inspection{}, err
		}
		if len(ids) != 1 {
			return Inspection{}, invalid("supply catalog_id or install exactly one portal catalog")
		}
		q.CatalogID = ids[0]
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	idx, err := portalcatalog.ReadIndex(root, q.CatalogID)
	if err != nil {
		return Inspection{}, err
	}
	var entry *portalcatalog.Entry
	for i := range idx.Entries {
		candidate := &idx.Entries[i]
		matched := candidate.CaptureID == q.CaptureID
		if q.SourceID != "" {
			// Derive the same identity as semantic_catalog without loading
			// unrelated publisher directories or scanning any other store.
			source := SemanticSource{Reference: Reference{Portal: candidate.Portal, Dataset: candidate.DatasetID}, SnapshotID: candidate.SnapshotID, CaptureID: candidate.CaptureID, TableID: candidate.TableID}
			matched = semanticSourceID(Scope{Origin: "catalog", CatalogID: q.CatalogID}, &source) == q.SourceID
		}
		if matched {
			if entry != nil {
				return Inspection{}, invalid("ambiguous identity in this catalog")
			}
			entry = candidate
		}
	}
	if entry == nil || entry.Status != "sampled" || !snapshot.DigestPattern.MatchString(entry.CaptureID) {
		return Inspection{}, invalid("expected a sampled entry in this catalog")
	}
	return inspectEntry(ctx, root, q, *entry)
}

func inspectEntry(ctx context.Context, root string, q InspectQuery, e portalcatalog.Entry) (Inspection, error) {
	page, err := portalcatalog.VerifiedPage(ctx, root, e)
	if err != nil {
		return Inspection{}, err
	}
	if err = ctx.Err(); err != nil {
		return Inspection{}, err
	}
	if page.Mode != e.SampleMode || page.CaptureID != e.CaptureID || q.CaptureID != "" && page.CaptureID != q.CaptureID || e.ResourceID != page.Request.ResourceID {
		return Inspection{}, fail("digest_mismatch", "catalog and captured mode or resource differ")
	}
	out := Inspection{Version: "inspect-sample/v1", Request: q, Portal: page.Portal, DatasetID: e.DatasetID, Title: page.Datasets[0].Title, Mode: page.Mode,
		CapturedRows: len(page.Rows), CapturedMore: page.More, CapturedOffset: page.Request.Offset, CapturedFilters: len(page.Request.Filters),
		Sources: page.Sources, GroupOptions: []string{}, Measures: []InspectMeasure{},
		Note: "Only the inspected slice. Coverage is not evidence of publisher completeness or source equivalence. Numeric checks exclude flagged cells. Geometry type counts alone do not verify spatial keys."}
	if q.SourceID != "" {
		out.ResolvedCapture = e.CaptureID
	}
	switch page.Mode {
	case "jsonstat_cells":
		page, err = portals.ReplayIdescatCube(ctx, root, portals.Lookup{ID: e.CaptureID})
		if err != nil {
			return Inspection{}, err
		}
		out.Scope = "saved_cube_query"
		out.Territory = page.IdescatSelection
		out.CapturedFilters = len(page.Request.Filters)
	case "csv", "geojson", "json":
		out.Scope = "saved_file_query"
		page, err = portals.ReplayFileSlice(ctx, root, page, q.Offset, q.Limit)
		if err != nil {
			return Inspection{}, err
		}
		out.Available = *page.Total
	case "arcgis_geojson", "diba_arcgis", "diba_cido", "diba_rest", "ine_series", "miteco_stations", "ree_series", "sepe_csv", "socrata", "ckan_datastore", "ods_records":
		out.Scope = "saved_page"
		out.Note += " No pages beyond the captured response are inferred."
	default:
		return Inspection{}, invalid("unsupported sample format")
	}
	if out.Scope != "saved_file_query" {
		out.Available = len(page.Rows)
		page.Rows = page.Rows[min(q.Offset, out.Available):min(q.Offset+q.Limit, out.Available)]
	}
	if len(page.Rows) == 0 {
		return Inspection{}, invalid("offset exceeds this saved query or page")
	}
	out.Rows = len(page.Rows)
	if end := q.Offset + out.Rows; end < out.Available {
		out.Next = &end
	}
	out.Profile, err = portalcatalog.Profile(page)
	if err != nil {
		return Inspection{}, err
	}
	if err = ctx.Err(); err != nil {
		return Inspection{}, err
	}
	out.describe(page)
	out.Spacing = portaljoin.ObservedSpacing(page.Request.Portal, page.Rows, out.Profile.Time)
	if q.GroupBy == "auto" {
		out.ResolvedGroup = out.chooseGroup(page)
		if out.ResolvedGroup == "" {
			out.Note += " No automatic key split this slice into 2 to 100 verified groups."
		}
	} else if q.GroupBy != "" && !slices.Contains(out.GroupOptions, q.GroupBy) {
		return Inspection{}, invalid("choose one group_by from group_options on this slice")
	}
	if err = out.summarize(ctx, page); err != nil {
		return Inspection{}, err
	}
	out.Digest, err = seal(out)
	return out, err
}
