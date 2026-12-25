package indicators

import (
	"context"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcedir"
	"slices"
)

type HistoryQuery struct {
	DirectoryIDs []string `json:"directory_ids,omitempty" jsonschema:"One to 24 saved releases of a single directory URL in access order."`
	Dataset      string   `json:"dataset_id,omitempty" jsonschema:"One exact dataset ID for directory history. Omit to compare all records."`
	ChangedOnly  bool     `json:"changes_only,omitempty" jsonschema:"Show changed or intermittently observed directory records."`
	PageRequest
	Versions []DataVersion `json:"versions,omitempty" jsonschema:"Alternatively, one to 16 ordered versions of one data query or pinned table."`
	Values   *SeriesFields `json:"values,omitempty" jsonschema:"Track one numeric field by exact keys across data versions, in the published scale."`
}

type DataVersion struct {
	Capture string   `json:"capture_id,omitempty"`
	Samples []string `json:"sample_ids,omitempty" jsonschema:"One to eight contiguous projected portal pages."`
	Table   string   `json:"table_id,omitempty"`
}
type SeriesFields struct {
	Field   string   `json:"field"`
	Keys    []string `json:"keys" jsonschema:"One to five exact fields for the observation key, with unchanged units and meaning across versions."`
	Decimal string   `json:"decimal,omitempty" jsonschema:"dot or comma for text fractions. Unspecified accepts text integers only."`
	Flags   []string `json:"flags,omitempty"`
	Details int      `json:"detail_limit,omitempty" jsonschema:"Up to 100 changes across the report. Zero gives counts and digests only. Request details only for public aggregates."`
}

type HistoryReport struct {
	Version     string              `json:"version"`
	Request     HistoryQuery        `json:"request"`
	Mode        string              `json:"mode"`
	Directories []sourcedir.Receipt `json:"directories,omitempty"`
	Summary     map[string]int      `json:"summary"`
	Rows        []SourceSeries      `json:"rows"`
	Total       int                 `json:"total"`
	Next        *int                `json:"next_offset,omitempty"`
	Note        string              `json:"note"`
	Digest      string              `json:"result_sha256,omitempty"`
}
type SourceSeries struct {
	Dataset  string        `json:"dataset_id"`
	Portal   string        `json:"portal,omitempty"`
	Resource string        `json:"resource_id,omitempty"`
	Versions []Observation `json:"versions"`
}
type Observation struct {
	Date        string          `json:"access_date"`
	Status      string          `json:"status"`
	Order       string          `json:"order_basis,omitempty"`
	RecordSHA   string          `json:"record_sha256,omitempty"`
	Edition     *Edition        `json:"edition,omitempty"`
	CountChange *int            `json:"published_count_change,omitempty"`
	Sources     []DataReceipt   `json:"sources,omitempty"`
	Metadata    *DataReceipt    `json:"metadata,omitempty"`
	Window      *Window         `json:"window,omitempty"`
	Coverage    *SeriesCoverage `json:"coverage,omitempty"`
	Delta       *ValueDelta     `json:"delta,omitempty"`
}
type DataReceipt struct {
	URL   string `json:"url"`
	Date  string `json:"access_date"`
	SHA   string `json:"sha256"`
	Bytes int    `json:"bytes"`
}
type Window struct {
	Rows      int    `json:"rows"`
	Offset    int    `json:"offset"`
	More      bool   `json:"more"`
	QuerySHA  string `json:"query_sha256"`
	RowsSHA   string `json:"rows_sha256"`
	SameQuery *bool  `json:"same_query,omitempty"`
}
type SeriesCoverage struct {
	Keys       int `json:"distinct_keys"`
	Duplicates int `json:"duplicate_keys"`
	NoKey      int `json:"unkeyed_rows"`
	Flagged    int `json:"flagged_rows"`
	Missing    int `json:"missing_rows"`
	Invalid    int `json:"invalid_rows"`
}

func historyRules(_ string, s *jsonschema.Schema) {
	one, dirs, versions, pages, keys, flags := 1, 24, 16, 8, 5, 4
	lo, hi := 0., 100.
	ids, v := s.Properties["directory_ids"], s.Properties["versions"]
	ids.MinItems, ids.MaxItems = &one, &dirs
	ids.Items.Pattern = snapshot.DigestPattern.String()
	v.MinItems, v.MaxItems = &one, &versions
	for _, k := range []string{"table_id", "capture_id"} {
		v.Items.Properties[k].Pattern = snapshot.DigestPattern.String()
	}
	samples := v.Items.Properties["sample_ids"]
	samples.MinItems, samples.MaxItems = &one, &pages
	samples.Items.Pattern = snapshot.DigestPattern.String()
	s.OneOf = []*jsonschema.Schema{{Required: []string{"directory_ids"}}, {Required: []string{"versions"}}}
	v.Items.OneOf = []*jsonschema.Schema{{Required: []string{"capture_id"}}, {Required: []string{"table_id"}}, {Required: []string{"sample_ids"}}}
	val := s.Properties["values"].Properties
	val["keys"].MinItems, val["keys"].MaxItems = &one, &keys
	val["decimal"].Enum = []any{"dot", "comma"}
	val["flags"].MaxItems = &flags
	val["detail_limit"].Minimum, val["detail_limit"].Maximum = &lo, &hi
	s.Properties["offset"].Minimum = &lo
}

func orderBasis(previous, day string) (string, error) {
	if previous == "" {
		return "", nil
	}
	if day < previous {
		return "", invalid("supply versions in ascending access date order")
	}
	if day == previous {
		return "supplied_order_same_day", nil
	}
	return "access_day", nil
}

func sourceHistory(ctx context.Context, root string, q HistoryQuery) (HistoryReport, error) {
	report := HistoryReport{Version: "source-history/v1", Request: q, Summary: map[string]int{}, Rows: []SourceSeries{}}
	if (len(q.DirectoryIDs) == 0) == (len(q.Versions) == 0) || len(q.DirectoryIDs) > 24 || len(q.Versions) > 16 {
		return HistoryReport{}, invalid("select one to 24 directories or one to 16 data versions")
	}
	var err error
	if len(q.DirectoryIDs) > 0 {
		if q.Values != nil || q.Offset < 0 || q.Offset > maxSources || q.Limit < 0 || q.Limit > 20 {
			return HistoryReport{}, invalid("directory history supports pagination and metadata only")
		}
		err = report.directories(ctx, root)
	} else {
		if q.ChangedOnly || q.Dataset != "" || q.Offset != 0 || q.Limit != 0 {
			return HistoryReport{}, invalid("use dataset_id, changes_only and pagination with directory_ids only")
		}
		err = report.data(ctx, root)
	}
	if err != nil {
		return HistoryReport{}, err
	}
	report.Digest, err = seal(report)
	if err != nil {
		return HistoryReport{}, err
	}
	return report, nil
}

// Preserve each selected document as a separate observation, including
// unchanged records. Absence from a page is not evidence of deletion.
func (h *HistoryReport) directories(ctx context.Context, root string) error {
	h.Mode = "directory"
	h.Note = "Directory positions correspond to directory_ids. Counts precede filters. Changes refer to metadata records and published counts only. Missing records may have moved to another page. Access order does not prove publication order."
	q := h.Request
	limit := q.Limit
	if limit == 0 {
		limit = 10
	}
	type item struct {
		sha     string
		edition *Edition
	}
	byID := map[string]map[int]item{}
	total := 0
	var prev, host string
	for i, id := range q.DirectoryIDs {
		if !snapshot.DigestPattern.MatchString(id) || slices.Contains(q.DirectoryIDs[:i], id) {
			return invalid("select distinct directory IDs")
		}
		rows, r, err := sourcedir.Entries(ctx, root, id)
		if err != nil {
			return err
		}
		if i > 0 && (r.URL != h.Directories[0].URL || r.Family != h.Directories[0].Family) {
			return invalid("directory URL or family changed")
		}
		if _, err := orderBasis(prev, r.AccessDate); err != nil {
			return err
		}
		prev = r.AccessDate
		h.Directories = append(h.Directories, r)
		total += len(rows)
		if total > 50000 {
			return fail("budget_exceeded", "select fewer directory releases")
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			if byID[row.ID] == nil {
				byID[row.ID] = map[int]item{}
			}
			if _, exists := byID[row.ID][i]; exists {
				return invalid("ambiguous dataset ID in directory")
			}
			host = row.Portal
			byID[row.ID][i] = item{row.SHA, edition(row, "")}
		}
		if len(byID) > maxSources {
			return fail("budget_exceeded", "select fewer directory records")
		}
	}
	keys := make([]string, 0, len(byID))
	for k := range byID {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h.Summary["datasets"] = len(keys)
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		series := SourceSeries{Dataset: key, Portal: host}
		changed := false
		for i, doc := range h.Directories {
			curr, seen := byID[key][i]
			prior, was := byID[key][i-1]
			obs := Observation{Date: doc.AccessDate, Edition: curr.edition, RecordSHA: curr.sha}
			if i > 0 {
				obs.Order, _ = orderBasis(h.Directories[i-1].AccessDate, obs.Date)
			}
			switch {
			case !seen:
				obs.Status = "not_observed"
			case i == 0:
				obs.Status = "baseline"
			case !was:
				obs.Status = "newly_observed"
			case curr.sha == prior.sha:
				obs.Status = "unchanged"
			default:
				obs.Status = "metadata_changed"
			}
			if i > 0 && (seen != was || seen && curr.sha != prior.sha) {
				changed = true
			}
			if seen && was && curr.edition.Records != nil && prior.edition.Records != nil {
				delta := *curr.edition.Records - *prior.edition.Records
				obs.CountChange = &delta
				if delta != 0 {
					h.Summary["published_count_changes"]++
				}
			}
			h.Summary[obs.Status]++
			series.Versions = append(series.Versions, obs)
		}
		if changed {
			h.Summary["changed_datasets"]++
		}
		if q.Dataset != "" && q.Dataset != key || q.ChangedOnly && !changed {
			continue
		}
		if h.Total >= q.Offset && len(h.Rows) < limit {
			h.Rows = append(h.Rows, series)
		}
		h.Total++
	}
	if n := q.Offset + len(h.Rows); n < h.Total {
		h.Next = &n
	}
	return nil
}
