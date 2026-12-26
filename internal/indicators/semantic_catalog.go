package indicators

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
)

const maxSources = 10000
const maxFields = 200000
const maxReport = 512 << 10

type Scope struct {
	Origin      string   `json:"origin,omitempty" jsonschema:"pack (default), catalog, directory, snapshot, table, capture, transit or mapping. Each selects one local collection."`
	CatalogID   string   `json:"catalog_id,omitempty" jsonschema:"Saved portal index. With directory_ids, join publisher evidence on host, dataset ID and access date."`
	Directories []string `json:"directory_ids,omitempty" jsonschema:"Up to 24 content-addressed publisher documents. Inventory them directly or attach them to a catalog."`
	TableID     string   `json:"table_id,omitempty" jsonschema:"Select a table and verify its visible CSV or Parquet columns when no projection is recorded."`
}
type SemanticQuery struct {
	SampleGrain string `json:"sample_grain,omitempty" jsonschema:"Require this automatically selected sample period in the saved catalog. Ambiguous or unconfirmed clocks do not match."`
	Structure   string `json:"structure,omitempty" jsonschema:"Screen saved catalog sample profiles for time, dimensions, geography or format. Use all for the full inventory. Does not verify comparability."`
	Acquisition string `json:"acquisition,omitempty" jsonschema:"Offline schema screen on a pinned or sole saved portal catalog. Use all, eligible or excluded. Does not verify publisher availability."`
	DocStatus   string `json:"documentation_status,omitempty" jsonschema:"Filter source metadata by evidence status."`
	DocAxis     string `json:"documentation_axis,omitempty" jsonschema:"Require this axis in dataset or column evidence."`
	Scope
	PageRequest
	ID        string `json:"source_id,omitempty"`
	Portal    string `json:"portal,omitempty"`
	Dataset   string `json:"dataset_id,omitempty"`
	SourceKey string `json:"source_key,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Indicator string `json:"indicator,omitempty" jsonschema:"Exact measure ID. Includes descriptive annotations."`
	Role      string `json:"role,omitempty"`
	Query     string `json:"query,omitempty"`
	Status    string `json:"status,omitempty" jsonschema:"contract, described, unclassified or metadata_only."`
}
type Reference struct {
	ID             string `json:"source_id"`
	SourceKey      string `json:"source_key,omitempty"`
	Portal         string `json:"portal,omitempty"`
	Dataset        string `json:"dataset_id"`
	Title          string `json:"title"`
	Publisher      string `json:"publisher,omitempty"`
	PublisherField string `json:"publisher_field,omitempty"`
	DirectoryID    string `json:"directory_id,omitempty"`
	URL            string `json:"url,omitempty"`
	Date           string `json:"access_date,omitempty"`
}
type SemanticSource struct {
	Structure     *StructureProfile    `json:"structure,omitempty"`
	Acquisition   *AcquisitionProfile  `json:"acquisition,omitempty"`
	Edition       *Edition             `json:"edition,omitempty"`
	Documentation *SourceDocumentation `json:"documentation,omitempty"`
	indexed       *portalcatalog.Entry
	Reference
	City           string    `json:"city,omitempty"`
	Month          string    `json:"month,omitempty"`
	SnapshotID     string    `json:"snapshot_id,omitempty"`
	TableID        string    `json:"table_id,omitempty"`
	CaptureID      string    `json:"capture_id,omitempty"`
	ScheduleID     string    `json:"schedule_id,omitempty"`
	SHA            string    `json:"input_sha256,omitempty"`
	Status         string    `json:"status"`
	Availability   string    `json:"availability"`
	Measures       []Measure `json:"measures"`
	Contracts      []string  `json:"comparison_indicators,omitempty"`
	ProfileColumns int       `json:"profile_columns,omitempty"`
	Names          string    `json:"fields_sha256,omitempty"`
	Schema         string    `json:"schema_sha256,omitempty"`
	Grain          string    `json:"sample_grain,omitempty"`
	defs           []entry
}
type Inventory struct {
	Documentation      *DocumentationInventory `json:"documentation,omitempty"`
	MeasurementIDs     map[string]int          `json:"measurement_ids,omitempty" jsonschema:"Field counts by measurement ID before filters. Includes repeated fields."`
	UnitFamilies       map[string]int          `json:"unit_families,omitempty" jsonschema:"Field counts by recognized canonical unit before filters."`
	Sources            int                     `json:"sources"`
	ByStatus           map[string]int          `json:"by_status"`
	ByAvailability     map[string]int          `json:"by_availability"`
	ByRole             map[string]int          `json:"by_role"`
	ByBasis            map[string]int          `json:"by_basis"`
	ByPortal           map[string]int          `json:"by_portal,omitempty"`
	Measures           int                     `json:"measures"`
	MeasurementUnits   int                     `json:"measurements_with_units"`
	Columns            int                     `json:"profile_columns"`
	Contracts          int                     `json:"comparison_definitions"`
	PublisherKnown     int                     `json:"with_publisher_label"`
	PublisherConflicts int                     `json:"publisher_conflicts"`
}
type SemanticPage struct {
	Structure   *StructureInventory   `json:"structure_inventory,omitempty"`
	Acquisition *AcquisitionInventory `json:"acquisition_inventory,omitempty"`
	Version     string                `json:"version"`
	Scope       Scope                 `json:"scope"`
	Inventory   Inventory             `json:"inventory"`
	Total       int                   `json:"total"`
	Rows        []SemanticSource      `json:"rows"`
	Next        *int                  `json:"next_offset,omitempty"`
	Note        string                `json:"note"`
	Digest      string                `json:"result_sha256,omitempty"`
}

func seal(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil || len(b)+100 > maxReport {
		return "", fail("budget_exceeded", "reduce page size or narrow the selection")
	}
	return snapshot.Hash(b), nil
}
func (q *Scope) validate() error {
	if q.Origin == "" {
		switch {
		case q.CatalogID != "":
			q.Origin = "catalog"
		case len(q.Directories) > 0:
			q.Origin = "directory"
		case q.TableID != "":
			q.Origin = "table"
		default:
			q.Origin = "pack"
		}
	}
	if !slices.Contains([]string{"pack", "catalog", "directory", "snapshot", "table", "capture", "transit", "mapping"}, q.Origin) ||
		(q.Origin == "catalog") != (q.CatalogID != "") || q.Origin == "directory" && len(q.Directories) == 0 ||
		q.TableID != "" && q.Origin != "table" || len(q.Directories) > 24 || len(q.Directories) > 0 && q.Origin != "directory" && q.Origin != "catalog" {
		return invalid("select one origin and its catalog_id, directory_ids or table_id")
	}
	slices.Sort(q.Directories)
	for i, id := range q.Directories {
		if !snapshot.DigestPattern.MatchString(id) || i > 0 && q.Directories[i-1] == id {
			return invalid("expected distinct directory IDs")
		}
	}
	return nil
}
func semanticSourceID(q Scope, s *SemanticSource) string {
	// Keep the ID independent of display text and optional publisher enrichment.
	identity := []string{q.Origin, q.CatalogID, s.Portal, s.Dataset, s.SourceKey, s.City, s.SnapshotID, s.CaptureID, s.TableID, s.ScheduleID}
	if q.Origin == "directory" {
		identity = append(identity, s.DirectoryID)
	}
	body, _ := json.Marshal(identity)
	return snapshot.Hash(body)
}

func (e library) collect(ctx context.Context, root string, q *Scope) ([]SemanticSource, Inventory, error) {
	var zero Inventory
	if err := q.validate(); err != nil {
		return nil, zero, err
	}
	if err := ctx.Err(); err != nil {
		return nil, zero, err
	}
	var a []SemanticSource
	var err error
	switch q.Origin {
	case "pack", "mapping":
		a, err = e.packSources(ctx, root, q.Origin)
	case "catalog", "directory":
		a, err = directorySources(ctx, root, *q)
	case "table":
		a, err = tableSources(ctx, root, q.TableID)
	case "snapshot":
		a, err = snapshotSources(ctx, root)
	case "capture":
		a, err = captureSources(ctx, root)
	case "transit":
		a, err = transitSources(root)
	}
	if err != nil {
		return nil, zero, err
	}
	if len(a) > maxSources {
		return nil, zero, fail("budget_exceeded", "select a collection with at most 10000 entries")
	}
	inv := Inventory{Sources: len(a), ByStatus: map[string]int{}, ByAvailability: map[string]int{}, ByRole: map[string]int{}, ByBasis: map[string]int{}, ByPortal: map[string]int{}}
	seen := map[string]bool{}
	for i := range a {
		s := &a[i]
		if err := ctx.Err(); err != nil {
			return nil, zero, err
		}
		if s.Title == "" {
			s.Title = s.Dataset
		}
		s.ID = semanticSourceID(*q, s)
		if seen[s.ID] {
			return nil, zero, invalid("ambiguous source identity")
		}
		seen[s.ID] = true
		if q.Origin == "directory" || q.Origin == "catalog" {
			if inv.Documentation == nil {
				inv.Documentation = &DocumentationInventory{}
			}
			inv.Documentation.count(s.Documentation)
		}
		if s.Measures == nil {
			s.Measures = []Measure{}
		}
		s.Status = "metadata_only"
		if len(s.Measures) > 0 {
			s.Status = "unclassified"
		}
		for _, m := range s.Measures {
			inv.Measures++
			if inv.Measures > maxFields {
				return nil, zero, fail("budget_exceeded", "more than 200000 semantic fields")
			}
			inv.ByRole[m.Role]++
			inv.ByBasis[m.Basis]++
			if m.Role != "unknown" {
				s.Status = "described"
			}
			if m.Role == "measurement" {
				increment(&inv.MeasurementIDs, m.ID)
				if m.Unit != "" {
					inv.MeasurementUnits++
					if u, ok := lookupUnit(m.Unit); ok {
						increment(&inv.UnitFamilies, u.unit)
					}
				}
			}
		}
		for _, d := range s.defs {
			s.Contracts = append(s.Contracts, d.Indicator)
		}
		if len(s.Contracts) > 0 {
			s.Status = "contract"
		}
		inv.Contracts += len(s.Contracts)
		inv.Columns += s.ProfileColumns
		inv.ByStatus[s.Status]++
		inv.ByAvailability[s.Availability]++
		if s.Portal != "" {
			inv.ByPortal[s.Portal]++
		}
		if s.Publisher != "" {
			inv.PublisherKnown++
		}
		if s.PublisherField == "conflict" {
			inv.PublisherConflicts++
		}
	}
	slices.SortFunc(a, func(x, y SemanticSource) int {
		return cmp.Or(cmp.Compare(x.Portal, y.Portal), cmp.Compare(x.Dataset, y.Dataset), cmp.Compare(x.SourceKey, y.SourceKey), cmp.Compare(x.ID, y.ID))
	})
	return a, inv, nil
}
func (e library) semantic(ctx context.Context, root string, q SemanticQuery) (SemanticPage, error) {
	out := SemanticPage{Version: "semantic-catalog/v1", Rows: []SemanticSource{}, Note: "Inventory precedes filters. Contract means at least one defined indicator, subject to coverage checks. Descriptive fields and units alone do not authorize comparison. Missing metadata stays unknown. Publisher names are labels, not proof of independence."}
	if q.SampleGrain != "" {
		if !slices.Contains(structureGrains, q.SampleGrain) {
			return SemanticPage{}, invalid("unknown catalog sample grain")
		}
		if q.Structure == "" {
			q.Structure = "all"
		}
	}
	if q.Acquisition != "" || q.Structure != "" {
		if q.Origin != "" && q.Origin != "catalog" || q.TableID != "" {
			return SemanticPage{}, invalid("acquisition and structure filters require a saved portal catalog")
		}
		if q.Acquisition != "" && !slices.Contains([]string{"eligible", "excluded", "all"}, q.Acquisition) {
			return SemanticPage{}, invalid("acquisition requires all, eligible or excluded")
		}
		if q.Structure != "" && !slices.Contains(structureChoices, q.Structure) {
			return SemanticPage{}, invalid("unknown catalog structure filter")
		}
		pins := SelectionQuery{CatalogID: q.CatalogID, Directories: q.Directories}
		if err := findScope(root, &pins); err != nil {
			return SemanticPage{}, err
		}
		q.Scope = Scope{Origin: "catalog", CatalogID: pins.CatalogID, Directories: pins.Directories}
	}
	rows, inv, err := e.collect(ctx, root, &q.Scope)
	if err != nil {
		return SemanticPage{}, err
	}
	if (q.DocAxis != "" || q.DocStatus != "") && q.Origin != "directory" && q.Origin != "catalog" {
		return SemanticPage{}, invalid("documentation filters require directory or catalog")
	}
	out.Scope, out.Inventory = q.Scope, inv
	if q.Structure != "" {
		out.Structure = structureInventory(rows)
		out.Note += " Structure features overlap and describe saved samples only. Inspect original axes with profile_portal before choosing a clock, geography or observation key."
	}
	if q.Acquisition != "" {
		out.Acquisition = acquisitionInventory(rows)
		out.Note += " Acquisition eligibility screens saved column profiles before filtering. Use acquire_source with dry_run to verify a question against the actual captures."
	}
	query := catalog.Normalize(q.Query)
	if query == "" && q.Query != "" {
		return SemanticPage{}, invalid("empty normalized query")
	}
	if q.Limit == 0 {
		q.Limit = 10
	}
	for _, r := range rows {
		if q.SampleGrain != "" && (r.Structure.Time == nil || !automaticAxis(*r.Structure.Time) || r.Structure.Time.Selected.Kind != q.SampleGrain) {
			continue
		}
		if q.Structure != "" && q.Structure != "all" && !slices.Contains(r.Structure.Features, q.Structure) {
			continue
		}
		if q.Acquisition == "eligible" && (r.Acquisition.Status != "eligible" || q.Indicator != "" && !slices.Contains(r.Acquisition.Measurements, q.Indicator)) || q.Acquisition == "excluded" && r.Acquisition.Status == "eligible" {
			continue
		}
		if !r.Documentation.hasAxis(q.DocAxis) || q.DocStatus != "" && q.DocStatus != r.Documentation.status() {
			continue
		}
		if q.ID != "" && q.ID != r.ID || q.Portal != "" && q.Portal != r.Portal || q.Dataset != "" && q.Dataset != r.Dataset || q.SourceKey != "" && q.SourceKey != r.SourceKey || q.Publisher != "" && !strings.EqualFold(q.Publisher, r.Publisher) || q.Status != "" && q.Status != r.Status {
			continue
		}
		found := query == "" || strings.Contains(catalog.Normalize(strings.Join([]string{r.Title, r.Publisher, r.SourceKey, r.Dataset, r.City, r.Portal}, " ")), query)
		match := q.Role == "" && q.Indicator == ""
		for _, m := range r.Measures {
			if q.Role != "" && m.Role != q.Role || q.Indicator != "" && m.ID != q.Indicator {
				continue
			}
			match = true
			if found || strings.Contains(catalog.Normalize(m.Field+" "+m.ID+" "+m.Label+" "+m.Unit), query) {
				found = true
				break
			}
		}
		if !match || !found {
			continue
		}
		if out.Total >= q.Offset && len(out.Rows) < q.Limit {
			out.Rows = append(out.Rows, r)
		}
		out.Total++
	}
	if n := q.Offset + len(out.Rows); n < out.Total {
		out.Next = &n
	}
	out.Digest, err = seal(out)
	return out, err
}
