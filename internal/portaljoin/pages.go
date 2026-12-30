package portaljoin

import (
	"context"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

const maxPages = 16
const byteLimit = 64 << 20

type Input struct {
	SnapshotID        string   `json:"snapshot_id,omitempty" jsonschema:"Verified CSV, flat JSON or GeoJSON operator pack snapshot. Use alone instead of capture, table or sample IDs."`
	FullCube          bool     `json:"full_cube,omitempty" jsonschema:"Use the complete filtered JSON-stat cube from a single verified Idescat capture. Preserves its projection."`
	SampleID          string   `json:"sample_id,omitempty" jsonschema:"Local sample ID from civic-expand or history ID from civic-history. Use alone instead of table or capture IDs."`
	TableIDs          []string `json:"table_ids,omitempty" jsonschema:"Two to sixteen ordered, disjoint files of one dataset with matching projections."`
	TableID           string   `json:"table_id,omitempty" jsonschema:"Local whole-file import ID. Use instead of capture_ids."`
	CaptureIDs        []string `json:"capture_ids,omitempty" jsonschema:"One to sixteen contiguous saved pages of the same portal query, in order."`
	SpaceFields       []string `json:"space_fields,omitempty" jsonschema:"Choose the exact ordered fields of a spatial candidate."`
	CRS               string   `json:"crs,omitempty" jsonschema:"For ambiguous geometry only. Declare EPSG:4326 or EPSG:25831 after verifying the source."`
	TimeFields        []string `json:"time_fields,omitempty" jsonschema:"Choose the exact ordered fields of a time candidate, including explicit-only clocks."`
	SourceTimezone    string   `json:"source_timezone,omitempty" jsonschema:"Interpret explicitly selected floating times in UTC or Europe/Madrid before bucketing."`
	MatchFields       []string `json:"match_fields,omitempty" jsonschema:"Require exact scalar equality by position across up to four additional fields per side."`
	MunicipalityField string   `json:"municipality_field,omitempty"`
	Columns           []string `json:"columns,omitempty" jsonschema:"Optional values to include in match rows. Up to eight captured fields."`
}
type ProfileRequest struct {
	IncludeFieldProfile bool     `json:"include_field_profile,omitempty" jsonschema:"Profile nontechnical columns of captured CKAN DataStore pages, without returning sample values."`
	SnapshotID          string   `json:"snapshot_id,omitempty" jsonschema:"Verified CSV, flat JSON or GeoJSON operator pack snapshot. Use alone instead of capture, table or sample IDs."`
	FullCube            bool     `json:"full_cube,omitempty" jsonschema:"Use the complete filtered JSON-stat cube from a single verified Idescat capture. Preserves its projection."`
	SampleID            string   `json:"sample_id,omitempty" jsonschema:"Local sample ID from civic-expand or history ID from civic-history. Use alone instead of table or capture IDs."`
	TableIDs            []string `json:"table_ids,omitempty" jsonschema:"Two to sixteen ordered, disjoint files of one dataset with matching projections."`
	TableID             string   `json:"table_id,omitempty" jsonschema:"Local whole-file import ID. Use instead of capture_ids."`
	CaptureIDs          []string `json:"capture_ids,omitempty" jsonschema:"One to sixteen saved pages in their original query order."`
	Timezone            string   `json:"timezone,omitempty"`
}
type PageInfo struct {
	CaptureID string           `json:"capture_id"`
	Offset    int              `json:"offset"`
	Rows      int              `json:"rows"`
	Sources   []portals.Source `json:"sources"`
}
type Scope struct {
	Pack             *PackSource               `json:"pack,omitempty"`
	IdescatSelection *portals.IdescatSelection `json:"idescat_selection,omitempty"`
	History          *HistoryScope             `json:"history,omitempty"`
	SampleID         string                    `json:"sample_id,omitempty"`
	SampleSources    []portals.Source          `json:"sample_sources,omitempty"`
	Tables           []TableInfo               `json:"tables,omitempty"`
	Table            *TableInfo                `json:"table,omitempty"`
	Portal           string                    `json:"portal"`
	DatasetID        string                    `json:"dataset_id"`
	Title            string                    `json:"title"`
	Mode             string                    `json:"mode"`
	Query            portals.Request           `json:"first_request"`
	Pages            []PageInfo                `json:"pages"`
	Rows             int                       `json:"rows"`
	Complete         bool                      `json:"complete_query"`
	Total            *int                      `json:"publisher_total,omitempty"`
	More             bool                      `json:"more"`
}
type table struct {
	scope  Scope
	fields []Field
	rows   []Row
}

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }
func invalid(detail string) error    { return fail("invalid_request", detail) }

func zone(name string) (*time.Location, error) {
	if name == "" {
		name = "Europe/Madrid"
	}
	if name != "Europe/Madrid" && name != "UTC" {
		return nil, invalid("timezone must be Europe/Madrid or UTC")
	}
	return time.LoadLocation(name)
}

// A capture contains unprojected publisher metadata. Inference is limited
// to the actual query output, including requested columns omitted as null.
func outputFields(p portals.Result) []Field {
	available := map[string]Field{}
	for _, f := range p.Datasets[0].Fields {
		available[f.Name] = f
	}
	add := map[string]bool{}
	for _, r := range p.Rows {
		for k := range r {
			add[k] = true
		}
	}
	for _, k := range p.Request.Columns {
		add[k] = true
	}
	if p.Request.GroupBy != "" {
		add[p.Request.GroupBy] = true
		add["civic_count"] = true
	} else if len(p.Request.Columns) == 0 {
		for k := range available {
			add[k] = true
		}
	}
	var fields []Field
	for k := range add {
		f := available[k]
		f.Name = k
		fields = append(fields, f)
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
	return fields
}

func compatible(first, next portals.Result) bool {
	a, b := first.Request, next.Request
	a.Offset, b.Offset = 0, 0
	if !reflect.DeepEqual(a, b) || first.Mode != next.Mode || !reflect.DeepEqual(first.Total, next.Total) || !reflect.DeepEqual(first.MatchedRecords, next.MatchedRecords) || !reflect.DeepEqual(first.IdescatSelection, next.IdescatSelection) {
		return false
	}
	l, r := first.Datasets[0], next.Datasets[0]
	if l.ID != r.ID || l.Updated != r.Updated || !reflect.DeepEqual(l.Resources, r.Resources) {
		return false
	}
	// REST fields can be inferred from a page. Merge those field lists.
	if first.Mode != "diba_rest" && first.Mode != "diba_cido" && !reflect.DeepEqual(l.Fields, r.Fields) {
		return false
	}
	// Complete-file adapters paginate locally. Their whole input must match.
	if first.Mode == "csv" || first.Mode == "json" || first.Mode == "geojson" || first.Mode == "diba_arcgis" || first.Mode == "jsonstat_cells" {
		if len(first.Sources) == 0 || len(next.Sources) == 0 || first.Sources[len(first.Sources)-1].SHA256 != next.Sources[len(next.Sources)-1].SHA256 {
			return false
		}
	}
	return true
}

func load(ctx context.Context, root string, ids []string, budget *int) (table, error) {
	if len(ids) < 1 || len(ids) > maxPages {
		return table{}, invalid("provide 1 to 16 capture_ids per input")
	}
	t := table{fields: []Field{}}
	var first portals.Result
	fields := map[string]Field{}
	for i, id := range ids {
		if ctx.Err() != nil {
			return table{}, ctx.Err()
		}
		if !snapshot.DigestPattern.MatchString(id) || slices.Contains(ids[:i], id) {
			return table{}, invalid("expected distinct SHA-256 capture IDs")
		}
		p, err := portals.Replay(ctx, root, portals.Lookup{ID: id})
		if err != nil {
			return table{}, err
		}
		for _, s := range p.Sources {
			if s.Extract != nil {
				*budget -= s.Extract.Bytes
			} else {
				*budget -= s.Bytes
			}
		}
		if *budget < 0 {
			return table{}, fail("budget_exceeded", "captured inputs exceed 64 MiB combined")
		}
		if len(p.Datasets) != 1 {
			return table{}, invalid("expected one dataset per page")
		}
		if i == 0 {
			first = p
			t.scope = Scope{Portal: p.Portal, DatasetID: p.Datasets[0].ID, Title: p.Datasets[0].Title, Mode: p.Mode, Query: p.Request, Total: p.Total, IdescatSelection: p.IdescatSelection}
		} else if !t.scope.More || p.Request.Offset != first.Request.Offset+len(t.rows) || !compatible(first, p) {
			return table{}, fail("incompatible_pages", "select consecutive pages of the same query, resource and edition without gaps or overlap")
		}
		for _, f := range outputFields(p) {
			if prev, seen := fields[f.Name]; seen && prev.Type != f.Type {
				return table{}, fail("incompatible_pages", "a field changed type across pages")
			}
			fields[f.Name] = f
		}
		t.scope.Pages = append(t.scope.Pages, PageInfo{id, p.Request.Offset, len(p.Rows), p.Sources})
		t.rows = append(t.rows, p.Rows...)
		t.scope.More = p.More
	}
	if len(fields) > 1024 {
		return table{}, fail("budget_exceeded", "project fewer columns before capture")
	}
	for _, f := range fields {
		t.fields = append(t.fields, f)
	}
	sort.Slice(t.fields, func(i, j int) bool { return t.fields[i].Name < t.fields[j].Name })
	t.scope.Rows = len(t.rows)
	t.scope.Complete = first.Request.Offset == 0 && !t.scope.More
	return t, nil
}

func checkColumns(fields []Field, names []string) error {
	if len(names) > 8 {
		return invalid("project up to eight columns per side")
	}
	for i, k := range names {
		if strings.TrimSpace(k) == "" || slices.Contains(names[:i], k) || !slices.ContainsFunc(fields, func(f Field) bool { return f.Name == k }) {
			return invalid("unknown or repeated capture column")
		}
	}
	return nil
}

func loadSide(ctx context.Context, root string, in Input, budget *int) (table, error) {
	if in.SnapshotID != "" {
		if in.FullCube || in.SampleID != "" || in.TableID != "" || in.TableIDs != nil || in.CaptureIDs != nil {
			return table{}, invalid("use snapshot_id alone")
		}
		return readPack(ctx, root, in.SnapshotID, budget)
	}
	if in.FullCube {
		if in.SampleID != "" || in.TableID != "" || in.TableIDs != nil || len(in.CaptureIDs) != 1 {
			return table{}, invalid("full_cube requires just one Idescat capture ID")
		}
		page, err := portals.ReplayIdescatCube(ctx, root, portals.Lookup{ID: in.CaptureIDs[0]})
		if err != nil {
			return table{}, err
		}
		for _, src := range page.Sources {
			*budget -= src.Bytes
		}
		if *budget < 0 {
			return table{}, fail("budget_exceeded", "cube inputs exceed the byte limit")
		}
		scope := Scope{Portal: page.Portal, DatasetID: page.Datasets[0].ID, Title: page.Datasets[0].Title, Mode: "jsonstat_cube", Query: page.Request, Total: page.Total, Complete: true, Rows: len(page.Rows), Pages: []PageInfo{{page.CaptureID, 0, len(page.Rows), page.Sources}}, IdescatSelection: page.IdescatSelection}
		return table{scope: scope, fields: outputFields(page), rows: page.Rows}, nil
	}
	if in.SampleID == "" {
		return loadInput(ctx, root, in.TableID, in.TableIDs, in.CaptureIDs, budget)
	}
	if in.TableID != "" || in.TableIDs != nil || in.CaptureIDs != nil {
		return table{}, invalid("use sample_id alone")
	}
	p, history, err := portals.ReadSampleSet(ctx, root, in.SampleID)
	if err != nil {
		return table{}, err
	}
	for _, src := range p.Sources {
		*budget -= src.Bytes
	}
	if *budget < 0 {
		return table{}, fail("budget_exceeded", "expanded input exceeds the byte limit")
	}
	return sampleTable(p, in.SampleID, history), nil
}

func sampleTable(p portals.Result, id string, h *portals.History) table {
	scope := Scope{Portal: p.Portal, DatasetID: p.Request.DatasetID, Title: p.Datasets[0].Title, Mode: p.Mode, Query: p.Request,
		Rows: len(p.Rows), More: p.More, Complete: p.Request.Offset == 0 && !p.More, Total: p.Total, SampleID: id, SampleSources: p.Sources, Pages: []PageInfo{}}
	if h != nil {
		scope.History = historyScope(h)
	}
	return table{scope: scope, fields: outputFields(p), rows: p.Rows}
}
