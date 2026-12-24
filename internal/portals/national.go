package portals

import (
	"context"
	"encoding/json"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// Only region-scoped, verified tables are listed. REData widget IDs and INE
// table IDs are publisher identifiers. Neither query accepts an arbitrary URL.
type nationalTable struct {
	id, title, source string // source is the INE series prefix or the REData widget path.
}

func nationalTables(portal string) []nationalTable {
	switch portal {
	case "ine":
		return ineTables
	case "ree":
		return reeTables
	}
	return nil
}

func (t nationalTable) endpoint(portal string, period int) string {
	if portal == "ine" {
		return "https://servicios.ine.es/wstempus/js/ES/DATOS_TABLA/" + t.id + "?nult=" + strconv.Itoa(period) + "&det=2&tip=AM&tv=70:9005"
	}
	year := strconv.Itoa(period)
	return "https://apidatos.ree.es/es/datos/" + t.source + "?start_date=" + year + "-01-01T00:00&end_date=" + year + "-12-31T23:59&time_trunc=month&geo_trunc=electric_system&geo_limit=ccaa&geo_ids=9"
}

func (t nationalTable) dataset(portal string) Dataset {
	d := Dataset{ID: t.id, Title: t.title + " · Catalunya", Fields: []Field{
		{"ccaa", "string", "INE autonomous community code"},
		{"territory", "string", "Autonomous community"},
		{"series_id", "string", "Publisher series identifier"},
		{"series", "string", "Published series label"},
		{"timestamp", "string", "Source timestamp with local offset"},
		{"date", "string", "Local reference date (YYYY-MM-DD)"},
		{"year", "integer", "Local reference year"},
		{"value", "number", "Published value, nullable and unscaled"},
	}}
	if portal == "ine" {
		d.Publisher = "Instituto Nacional de Estadística"
		d.URL = t.endpoint(portal, 4)
		d.Fields = append(d.Fields,
			Field{"period", "string", "INE period name"},
			Field{"unit", "string", "INE unit label"},
			Field{"scale_factor", "string", "INE multiplier, not applied to value"},
			Field{"status", "string", "INE publication status"},
		)
	} else {
		d.Publisher = "Red Eléctrica"
		d.URL = t.endpoint(portal, 2025)
		d.Fields = append(d.Fields,
			Field{"ree_geo_id", "string", "REData CCAA selector in the source URL"},
			Field{"group_id", "string", "Publisher group identifier, if any"},
			Field{"percentage", "number", "Publisher percentage field, as supplied"},
		)
	}
	return d
}

// NationalDatasets exposes the same curated catalogue used by search and query.
func NationalDatasets(portal string) []Dataset {
	var out []Dataset
	for _, t := range nationalTables(portal) {
		out = append(out, t.dataset(portal))
	}
	return out
}

func national(ctx context.Context, op string, q Request, fetch Fetch) (Result, error) {
	if q.ResourceID != "" {
		return Result{}, fail("invalid_request", "national tables have no separate resource ID")
	}
	note := "Selected INE tables for Catalunya (09). filters.nult selects 1–12 latest observations per series (default 4). Values retain their published units and scale. Nulls are missing."
	if q.Portal == "ree" {
		note = "Selected REData widgets for Catalunya (geo_ids=9). filters.year selects one year from 2015 through the current year (default 2025). Only reported months are returned. Totals can overlap component series."
	}
	if op == "search" {
		query := catalog.Normalize(q.Query)
		out := Result{Mode: "curated_catalog", Note: note}
		total := 0
		for _, d := range NationalDatasets(q.Portal) {
			if !strings.Contains(catalog.Normalize(d.ID+" "+d.Title+" Cataluña Catalonia "+d.Publisher), query) {
				continue
			}
			if total >= q.Offset && len(out.Datasets) < q.Limit {
				out.Datasets = append(out.Datasets, d)
			}
			total++
		}
		out.Total = count(total)
		out.More = q.Offset+len(out.Datasets) < total
		return out, nil
	}
	for _, t := range nationalTables(q.Portal) {
		if t.id != q.DatasetID {
			continue
		}
		d := t.dataset(q.Portal)
		if op == "describe" {
			return Result{Datasets: []Dataset{d}, Mode: "curated_catalog", Note: note}, nil
		}
		key, period, lo, hi := "nult", 4, 1, 12
		if q.Portal == "ree" {
			key, period, lo, hi = "year", 2025, 2015, time.Now().UTC().Year()
		}
		if s, ok := q.Filters[key]; ok {
			n, err := strconv.Atoi(s)
			if err != nil || strconv.Itoa(n) != s || n < lo || n > hi {
				return Result{}, fail("invalid_request", "invalid "+key+" for this table. "+note)
			}
			period = n
			q.Filters = maps.Clone(q.Filters)
			delete(q.Filters, key)
		}
		if err := checkFields(d.Fields, q); err != nil {
			return Result{}, err
		}
		d.URL = t.endpoint(q.Portal, period)
		b, err := fetch(ctx, d.URL)
		if err != nil {
			return Result{}, err
		}
		if !tabular.UniqueJSON(b) {
			return Result{}, fail("schema_changed", "invalid national data JSON")
		}
		var rows []map[string]any
		if q.Portal == "ine" {
			rows, err = ineRows(b, t, period)
		} else {
			rows, err = reeRows(b, t, period)
		}
		if err != nil {
			return Result{}, err
		}
		out, err := pageRows(rows, d.Fields, q)
		if err != nil {
			return Result{}, err
		}
		out.Datasets = []Dataset{d}
		out.Mode = q.Portal + "_series"
		out.Note = note + " Total counts matching observations in this window."
		return out, nil
	}
	return Result{}, fail("invalid_request", "choose a table from the curated portal catalogue")
}

// Require an explicit number or null. A missing key must not turn into zero.
func publishedNumber(raw json.RawMessage) (any, bool) {
	if string(raw) == "null" {
		return nil, true
	}
	var n float64
	if json.Unmarshal(raw, &n) != nil {
		return nil, false
	}
	return n, true
}
