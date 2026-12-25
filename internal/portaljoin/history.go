package portaljoin

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

type HistoryScope struct {
	BaseSampleID string   `json:"base_sample_id"`
	Sampled      int      `json:"sampled_rows"`
	Duplicates   int      `json:"duplicates"`
	PrimaryRows  int      `json:"primary_rows"`
	PrimaryTotal int      `json:"primary_total"`
	Resources    int      `json:"resources"`
	Cautions     []string `json:"cautions"`
}

func historyScope(h *portals.History) *HistoryScope {
	v := &HistoryScope{BaseSampleID: h.Manifest.BaseSampleID, Sampled: h.Sampled, Duplicates: h.Sampled - len(h.Combined.Rows), PrimaryRows: h.PrimaryRows, PrimaryTotal: h.PrimaryTotal, Resources: h.Resources}
	v.Cautions = []string{"Coverage is limited to observed rows. Period and location extremes are targeted samples. Counts do not estimate prevalence."}
	if h.Resources > 1 {
		v.Cautions = append(v.Cautions, "Rows from separate releases are distinct. An entity or observation may recur across releases.")
	}
	id := h.Base.Request.DatasetID
	if adapters.AnnualOnly(h.Base.Portal, id) {
		v.Cautions = append(v.Cautions, "Day and month appear ambiguous in the API. Annual precision only. No dates have been swapped.")
	}
	if note := adapters.HistoryCaution(h.Base.Portal, id); note != "" {
		v.Cautions = append(v.Cautions, note)
	}
	return v
}

type HistoryBaseline struct {
	Rows           int `json:"rows"`
	EligibleRows   int `json:"eligible_rows"`
	Buckets        int `json:"buckets"`
	Municipalities int `json:"municipalities"`
}
type HistorySlice struct {
	Recovered      int                  `json:"recovered_coordinates,omitempty"`
	Query          portals.HistoryQuery `json:"query"`
	ResourceName   string               `json:"resource_name,omitempty"`
	Source         portals.Source       `json:"source"`
	Rows           int                  `json:"rows"`
	Added          int                  `json:"added"`
	EligibleRows   int                  `json:"eligible_rows"`
	Municipalities int                  `json:"municipalities"`
	Districts      int                  `json:"districts"`
	Start          string               `json:"start,omitempty"`
	End            string               `json:"end,omitempty"`
}
type HistoryRequest struct {
	HistoryID         string   `json:"history_id" jsonschema:"Local digest produced by civic-history -analyze."`
	TerritoryTableIDs []string `json:"territory_table_ids" jsonschema:"Verified municipal polygon table IDs in import order."`
	DistrictTableID   string   `json:"district_table_id,omitempty" jsonschema:"Optional verified Barcelona district layer."`
	Timezone          string   `json:"timezone,omitempty"`
}
type HistoryResult struct {
	YearRanges        map[string]int `json:"year_ranges,omitempty"`
	Version           string         `json:"version"`
	Timezone          string         `json:"timezone"`
	TerritoryTableIDs []string       `json:"territory_table_ids"`
	DistrictTableID   string         `json:"district_table_id,omitempty"`
	ResultSHA256      string         `json:"result_sha256,omitempty"`
	HistoryID         string         `json:"history_id"`
	*HistoryScope
	Coverage           Coverage         `json:"coverage"`
	Baseline           HistoryBaseline  `json:"baseline"`
	PrimaryComplete    bool             `json:"primary_complete"`
	Years              map[string]int   `json:"years"`
	Districts          []MunicipalCount `json:"districts"`
	DistrictExclusions map[string]int   `json:"district_exclusions,omitempty"`
	IntersectionCodes  []string         `json:"intersection_codes,omitempty"`
	Pages              []HistorySlice   `json:"pages"`
}

func HistoryCoverage(ctx context.Context, h *portals.History, t *Territories, d *Districts, timezone string) (HistoryResult, error) {
	loc, err := zone(timezone)
	if err != nil {
		return HistoryResult{}, err
	}
	// Re-evaluate the original rows with the same time precision and field
	// rules as the history. Comparing prefix days with historical years
	// would hide newly observed years in ambiguous date columns.
	first, err := measure(ctx, sampleTable(h.Base, h.Manifest.BaseSampleID, h), loc, t)
	if err != nil {
		return HistoryResult{}, err
	}
	p, err := measure(ctx, sampleTable(h.Combined, h.ID, h), loc, t)
	if err != nil {
		return HistoryResult{}, err
	}
	c := p.Coverage
	out := HistoryResult{HistoryID: h.ID, HistoryScope: c.Scope.History, Coverage: c,
		Baseline:        HistoryBaseline{first.Coverage.Scope.Rows, first.Coverage.EligibleRows, len(first.Coverage.Buckets), len(first.Coverage.Territories)},
		PrimaryComplete: h.PrimaryRows == h.PrimaryTotal, Years: map[string]int{}, Districts: []MunicipalCount{}, DistrictExclusions: map[string]int{}}
	if c.Scope.DatasetID == "375x-2wzk" {
		out.YearRanges = map[string]int{}
		for _, row := range h.Combined.Rows {
			if isYearRange(timeText(row["any"])) {
				out.YearRanges[timeText(row["any"])]++
			}
		}
	}
	byRow := map[int]*locatedRow{}
	district := map[int]string{}
	counts := map[string]int{}
	for i := range p.locations {
		v := &p.locations[i]
		byRow[v.key.index] = v
		out.Years[v.at.Format("2006")]++
		if v.code == "080193" && d != nil {
			code, reason, err := d.locate(ctx, &v.key)
			if err != nil {
				return HistoryResult{}, err
			}
			if reason != "" {
				out.DistrictExclusions[reason]++
			} else {
				district[v.key.index] = code
				counts[code]++
			}
		}
	}
	for code, n := range counts {
		name, _ := d.Name(code)
		out.Districts = append(out.Districts, MunicipalCount{code, name, n})
	}
	sort.Slice(out.Districts, func(i, j int) bool { return out.Districts[i].Code < out.Districts[j].Code })
	if p.polygon && c.Excluded["boundary_or_crossing"] > 0 {
		overlap := map[string]bool{}
		space := spatialAxis(p.data).Selected
		for _, row := range p.data.rows {
			shape, why := parseArea(row, *space)
			if why != "" {
				continue
			}
			k := keyed{area: shape}
			_, reason, err := t.locate(ctx, &k)
			if err != nil {
				return HistoryResult{}, err
			}
			if reason != "boundary_or_crossing" {
				continue
			}
			codes, err := t.Intersections(ctx, &k)
			if err != nil {
				return HistoryResult{}, err
			}
			for _, code := range codes {
				overlap[code] = true
			}
		}
		for code := range overlap {
			out.IntersectionCodes = append(out.IntersectionCodes, code)
		}
		slices.Sort(out.IntersectionCodes)
	}
	for i, page := range h.Manifest.Pages {
		if page.Query.Order == "count" {
			continue
		}
		a := HistorySlice{Recovered: page.Recovered, Query: page.Query, Source: page.Source, Rows: page.Rows, Added: h.Added[i]}
		resource := page.Query.ResourceID
		if resource == "" {
			resource = h.Base.Request.ResourceID
		}
		for _, r := range h.Base.Datasets[0].Resources {
			if r.ID == resource {
				a.ResourceName = r.Name
			}
		}
		var start, last time.Time
		areas, ds := map[string]bool{}, map[string]bool{}
		for _, idx := range h.Indices[i] {
			v := byRow[idx]
			if v == nil {
				continue
			}
			a.EligibleRows++
			areas[v.code] = true
			if code := district[idx]; code != "" {
				ds[code] = true
			}
			if start.IsZero() || v.at.Before(start) {
				start = v.at
			}
			if last.IsZero() || v.at.After(last) {
				last = v.at
			}
		}
		if !start.IsZero() {
			a.Start = formatBucket(start, c.Grain)
			a.End = formatBucket(nextPeriod(last, c.Grain), c.Grain)
		}
		a.Municipalities = len(areas)
		a.Districts = len(ds)
		out.Pages = append(out.Pages, a)
	}
	out.Version = "portal-history-coverage/v1"
	out.Timezone = loc.String()
	out.TerritoryTableIDs = t.IDs()
	if d != nil {
		out.DistrictTableID = d.index.ids[0]
	}
	out.ResultSHA256, err = digest(out)
	return out, err
}

func GetHistory(ctx context.Context, root string, q HistoryRequest) (HistoryResult, error) {
	if _, err := zone(q.Timezone); err != nil {
		return HistoryResult{}, err
	}
	h, err := portals.ReadHistory(ctx, root, q.HistoryID)
	if err != nil {
		return HistoryResult{}, err
	}
	t, err := LoadTerritories(ctx, root, q.TerritoryTableIDs)
	if err != nil {
		return HistoryResult{}, err
	}
	var d *Districts
	if q.DistrictTableID != "" {
		d, err = LoadDistricts(ctx, root, q.DistrictTableID)
		if err != nil {
			return HistoryResult{}, err
		}
	}
	return HistoryCoverage(ctx, h, t, d, q.Timezone)
}

func isYearRange(s string) bool {
	if len(s) != 9 || s[4] != '-' {
		return false
	}
	a, ok := timeDigits(s[:4], 4, 4)
	b, valid := timeDigits(s[5:], 4, 4)
	return ok && valid && a > 0 && a < b
}
func overlappingHistory(a, b Scope) bool {
	if a.SampleID == "" || b.SampleID == "" || a.History == nil && b.History == nil {
		return false
	}
	return a.Portal == b.Portal && a.DatasetID == b.DatasetID && (a.Query.ResourceID == b.Query.ResourceID || a.History != nil && a.History.Resources > 1 || b.History != nil && b.History.Resources > 1)
}
