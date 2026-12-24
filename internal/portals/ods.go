package portals

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

var odsHosts = map[string]string{
	"fgc":       "dadesobertes.fgc.cat",
	"occitanie": "data.laregion.fr",
	"sncf":      "ressources.data.sncf.com",
}

const odsPath = "/api/explore/v2.1/catalog/datasets"
const odsBatch = 100
const odsWindow = 10000

var odsID = regexp.MustCompile("^[A-Za-z0-9_-]{1,160}$")
var odsColumn = regexp.MustCompile("^[A-Za-z0-9_]+$")

// ODSQL requires back quotes for numeric field names and reserved words.
// https://help.opendatasoft.com/apis/ods-explore-v2/explore_v2.1.html
func odsName(name string) string {
	switch strings.ToLower(name) {
	case "and", "as", "asc", "avg", "by", "count", "date_format", "day", "dayofweek",
		"desc", "distinct", "equi", "false", "group", "hour", "ifnull", "or", "limit",
		"lower", "max", "millisecond", "min", "minute", "month", "not", "null",
		"quarter", "range", "search", "second", "select", "sum", "top", "true",
		"upper", "where", "year":
		return "`" + name + "`"
	}
	if name[0] >= '0' && name[0] <= '9' {
		return "`" + name + "`"
	}
	return name
}

type odsEntry struct {
	ID          string  `json:"dataset_id"`
	HasRecords  *bool   `json:"has_records"`
	DataVisible *bool   `json:"data_visible"`
	Fields      []Field `json:"fields"`
	Metas       struct {
		Default struct {
			Title, Publisher, License, Modified string
			Catalan                             string `json:"title_ca"`
			Spanish                             string `json:"title_es"`
		}
	}
}

func (e odsEntry) dataset(portal string) (Dataset, error) {
	m := e.Metas.Default
	if !odsID.MatchString(e.ID) || strings.TrimSpace(m.Title) == "" || e.Fields == nil || e.HasRecords == nil || e.DataVisible == nil {
		return Dataset{}, fail("schema_changed", "invalid Explore catalogue entry")
	}
	if err := checkFields(e.Fields, Request{}); err != nil {
		return Dataset{}, err
	}
	mode := "ods_metadata"
	if *e.HasRecords && *e.DataVisible && len(e.Fields) > 0 {
		mode = "ods_records"
	}
	return Dataset{
		ID: e.ID, Title: m.Title, License: m.License, Publisher: m.Publisher, Updated: m.Modified,
		URL:       "https://" + odsHosts[portal] + "/explore/dataset/" + e.ID + "/",
		Fields:    e.Fields,
		Resources: []Resource{{ID: e.ID, Name: m.Title, Format: "JSON", Mode: mode}},
	}, nil
}

// ODSCatalogURL identifies a fixed-size Explore page used by both search and
// offline catalogue indexing. Only registered portals are reachable.
func ODSCatalogURL(portal string, offset int) string {
	host := odsHosts[portal]
	if host == "" || offset < 0 || offset%odsBatch != 0 || offset > odsWindow-odsBatch {
		return ""
	}
	return "https://" + host + odsPath + "?limit=100&offset=" + strconv.Itoa(offset) + "&order_by=dataset_id"
}

// The per-dataset metadata used by a probe may be an unmodified JSON
// object from a pinned bulk catalogue page on the same host.
func validODSExtract(q Request, raw string, p payload) bool {
	host := odsHosts[q.Portal]
	if host == "" || p.ResolvedURL != "" || !odsID.MatchString(q.DatasetID) || raw != "https://"+host+odsPath+"/"+q.DatasetID {
		return false
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return false
	}
	offset, err := strconv.Atoi(u.Query().Get("offset"))
	return err == nil && p.URL == ODSCatalogURL(q.Portal, offset)
}

type odsPage[T any] struct {
	Total   *int `json:"total_count"`
	Results []T  `json:"results"`
}

func decodeODSPage[T any](b []byte, offset, limit int) (odsPage[T], error) {
	var p odsPage[T]
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if !tabular.UniqueJSON(b) || dec.Decode(&p) != nil || p.Total == nil || *p.Total < 0 || p.Results == nil || len(p.Results) != min(limit, max(0, *p.Total-offset)) {
		return odsPage[T]{}, fail("schema_changed", "invalid or incomplete Explore page")
	}
	return p, nil
}

// ODSCatalogPage decodes a complete saved discovery page, including source
// fields. A metadata-only entry is not evidence that records can be read.
func ODSCatalogPage(portal string, offset int, data []byte) ([]Dataset, int, error) {
	items, total, err := odsCatalogItems(portal, offset, data)
	if err != nil {
		return nil, 0, err
	}
	ds := make([]Dataset, len(items))
	for i, item := range items {
		ds[i] = item.dataset
	}
	return ds, total, nil
}

type odsItem struct {
	dataset Dataset
	titles  string
	raw     json.RawMessage
}

func odsCatalogItems(portal string, offset int, data []byte) ([]odsItem, int, error) {
	if ODSCatalogURL(portal, offset) == "" {
		return nil, 0, fail("invalid_request", "invalid Explore portal or catalogue offset")
	}
	page, err := decodeODSPage[json.RawMessage](data, offset, odsBatch)
	if err != nil {
		return nil, 0, err
	}
	items := make([]odsItem, 0, len(page.Results))
	seen := map[string]bool{}
	for _, raw := range page.Results {
		var e odsEntry
		if json.Unmarshal(raw, &e) != nil {
			return nil, 0, fail("schema_changed", "invalid Explore catalogue metadata")
		}
		d, err := e.dataset(portal)
		if err != nil {
			return nil, 0, err
		}
		if seen[d.ID] {
			return nil, 0, fail("schema_changed", "duplicate Explore dataset ID")
		}
		seen[d.ID] = true
		items = append(items, odsItem{dataset: d, titles: e.Metas.Default.Catalan + " " + e.Metas.Default.Spanish, raw: raw})
	}
	return items, *page.Total, nil
}

// Discovery first reads a small full-width page. A single record or a
// projected page can fit when complex shapes or large text exceed the cap.
func odsOptions(portal string, d Dataset) []Request {
	q := Request{Portal: portal, DatasetID: d.ID, Limit: 5}
	options := []Request{q}
	q.Limit = 1
	options = append(options, q)
	if _, ok := rtSpec(portal, d.ID); ok {
		return options // The file descriptor fields do not describe the decoded rows.
	}
	for _, f := range d.Fields {
		if f.Type == "geo_shape" || f.Type == "file" || !odsColumn.MatchString(f.Name) {
			continue
		}
		q.Columns = append(q.Columns, f.Name)
		if len(q.Columns) == 12 {
			break
		}
	}
	if len(q.Columns) > 0 && len(q.Columns) < len(d.Fields) {
		options = append(options, q)
	}
	return options
}

func odsSearch(ctx context.Context, q Request, fetch Fetch) (Result, error) {
	// Filter the small metadata catalogues locally. Never accept a raw
	// publisher query expression from a search term.
	term := catalog.Normalize(q.Query)
	if q.Query != "" && term == "" {
		return Result{}, fail("invalid_request", "expected searchable words")
	}
	var hits []Dataset
	seen := map[string]bool{}
	total := 0
	for offset := 0; offset == 0 || offset < total; offset += odsBatch {
		b, err := fetch(ctx, ODSCatalogURL(q.Portal, offset))
		if err != nil {
			return Result{}, err
		}
		page, n, err := odsCatalogItems(q.Portal, offset, b)
		if err != nil {
			return Result{}, err
		}
		if n > maxCalls*odsBatch {
			return Result{}, fail("budget_exceeded", "Explore catalogue exceeds the discovery budget")
		}
		if offset > 0 && n != total {
			return Result{}, fail("inconsistent_data", "Explore catalogue changed between pages")
		}
		total = n
		for _, item := range page {
			d := item.dataset
			if seen[d.ID] {
				return Result{}, fail("inconsistent_data", "repeated Explore dataset across pages")
			}
			seen[d.ID] = true
			if term == "" || strings.Contains(catalog.Normalize(d.ID+" "+d.Title+" "+d.Publisher+" "+item.titles), term) {
				d.Fields = nil
				if spec, ok := rtSpec(q.Portal, d.ID); ok {
					d.Resources = append([]Resource{fgcResource(spec)}, d.Resources...)
				}
				hits = append(hits, d)
			}
		}
	}
	page, more := slicePage(hits, q)
	return Result{Mode: "ods_catalog", Datasets: page, More: more, Total: count(len(hits))}, nil
}

func ods(ctx context.Context, op string, q Request, fetch Fetch) (Result, error) {
	host := odsHosts[q.Portal]
	if host == "" {
		return Result{}, fail("invalid_request", "unsupported Explore portal")
	}
	if op == "search" {
		return odsSearch(ctx, q, fetch)
	}
	spec, realtime := rtSpec(q.Portal, q.DatasetID)
	if !odsID.MatchString(q.DatasetID) || q.ResourceID != "" && q.ResourceID != q.DatasetID && !(realtime && q.ResourceID == fgcRTResource) {
		return Result{}, fail("invalid_request", "expected an Explore dataset ID and no other resource")
	}
	_, legacy := ctx.Value(legacyFGCPointer{}).(bool)
	decoded := realtime && !legacy && q.ResourceID != q.DatasetID
	if !decoded && op == "query" && q.Offset+q.Limit > odsWindow {
		return Result{}, fail("invalid_request", "Explore record pages must stay within the first 10000 matches")
	}
	endpoint := "https://" + host + odsPath + "/" + q.DatasetID
	b, err := fetch(ctx, endpoint)
	if err != nil {
		return Result{}, err
	}
	var entry odsEntry
	if !tabular.UniqueJSON(b) || json.Unmarshal(b, &entry) != nil || entry.ID != q.DatasetID {
		return Result{}, fail("schema_changed", "expected the requested Explore dataset")
	}
	d, err := entry.dataset(q.Portal)
	if err != nil {
		return Result{}, err
	}
	if decoded {
		return fgcRealtime(ctx, op, q, d, spec, fetch)
	}
	out := Result{Mode: d.Resources[0].Mode, Datasets: []Dataset{d}}
	if op == "describe" {
		out.Total = count(len(d.Fields))
		out.Datasets[0].Fields, out.More = slicePage(d.Fields, q)
		return out, nil
	}
	if out.Mode != "ods_records" {
		return Result{}, fail("unsupported_resource", "no visible Explore records with a published schema")
	}
	if err := checkFields(d.Fields, q); err != nil {
		return Result{}, err
	}
	params, err := odsParams(d.Fields, q)
	if err != nil {
		return Result{}, err
	}
	b, err = fetch(ctx, endpoint+"/records?"+params.Encode())
	if err != nil {
		return Result{}, err
	}
	page, err := decodeODSPage[map[string]any](b, q.Offset, q.Limit)
	if err != nil {
		return Result{}, err
	}
	allowed := map[string]string{}
	for _, f := range d.Fields {
		if _, filtered := q.Filters[f.Name]; len(q.Columns) == 0 || slices.Contains(q.Columns, f.Name) || filtered {
			allowed[f.Name] = f.Type
		}
	}
	for _, r := range page.Results {
		if len(r) != len(allowed) {
			return Result{}, fail("schema_changed", "missing or extra Explore record fields")
		}
		for k, got := range r {
			kind, ok := allowed[k]
			if !ok {
				return Result{}, fail("schema_changed", "unexpected Explore record field")
			}
			if want, filtered := q.Filters[k]; filtered && !odsEqual(kind, got, want) {
				return Result{}, fail("inconsistent_data", "Explore returned a row outside the requested equality filters")
			}
			if len(q.Columns) > 0 && !slices.Contains(q.Columns, k) {
				delete(r, k)
			}
		}
	}
	out.Total = page.Total
	out.Rows = page.Results
	out.More = q.Offset+len(out.Rows) < *page.Total
	out.Note = "Explore equality uses publisher types. Record order is publisher-defined and may change between calls. Only the first 10000 matches are accessible."
	return out, nil
}

// Include filter fields in the request even when not projected. Confirm that
// the response respects the filters before removing those fields from output.
func odsEqual(kind string, got any, want string) bool {
	switch v := got.(type) {
	case string:
		if kind == "datetime" {
			a, err := time.Parse(time.RFC3339, v)
			b, _ := time.Parse(time.RFC3339, want)
			return err == nil && a.Equal(b)
		}
		return (kind == "date" || kind == "text") && v == want
	case bool:
		return kind == "boolean" && strconv.FormatBool(v) == want
	case json.Number:
		if kind == "int" {
			a, err := v.Int64()
			b, _ := strconv.ParseInt(want, 10, 64)
			return err == nil && a == b
		}
		a, err := v.Float64()
		b, _ := strconv.ParseFloat(want, 64)
		return kind == "double" && err == nil && a == b
	}
	return false
}

func odsParams(fields []Field, q Request) (url.Values, error) {
	p := url.Values{"limit": {strconv.Itoa(q.Limit)}, "offset": {strconv.Itoa(q.Offset)}}
	for _, name := range q.Columns {
		if !odsColumn.MatchString(name) {
			return nil, fail("invalid_request", "unsupported Explore projection identifier")
		}
	}
	projection := slices.Clone(q.Columns)
	types := map[string]string{}
	for _, f := range fields {
		types[f.Name] = f.Type
	}
	var filters []string
	for _, k := range slices.Sorted(maps.Keys(q.Filters)) {
		lit, ok := odsLiteral(types[k], q.Filters[k])
		if !odsColumn.MatchString(k) || !ok {
			return nil, fail("invalid_request", "unsupported Explore filter field or literal")
		}
		filters = append(filters, odsName(k)+"="+lit)
		if len(projection) > 0 && !slices.Contains(projection, k) {
			projection = append(projection, k)
		}
	}
	if len(projection) > 0 {
		for i, k := range projection {
			projection[i] = odsName(k)
		}
		p.Set("select", strings.Join(projection, ","))
	}
	if len(filters) > 0 {
		p.Set("where", strings.Join(filters, " AND "))
	}
	return p, nil
}

// Only generate typed ODSQL equality predicates. Reject text requiring
// quoted-literal escapes rather than guessing the publisher's escaping rules.
func odsLiteral(kind, v string) (string, bool) {
	switch kind {
	case "text":
		return "\"" + v + "\"", !strings.ContainsAny(v, "\"\\")
	case "boolean":
		return v, v == "true" || v == "false"
	case "int":
		n, err := strconv.ParseInt(v, 10, 64)
		return strconv.FormatInt(n, 10), err == nil
	case "double":
		if len(v) > 0 && (v[0] == '-' || v[0] >= '0' && v[0] <= '9') && json.Valid([]byte(v)) {
			n, err := strconv.ParseFloat(v, 64)
			return strconv.FormatFloat(n, 'f', -1, 64), err == nil
		}
	case "date", "datetime":
		layout := time.DateOnly
		if kind == "datetime" {
			layout = time.RFC3339
		}
		_, err := time.Parse(layout, v)
		return "date'" + v + "'", err == nil
	}
	return "", false
}
