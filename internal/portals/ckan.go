package portals

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// Only documented CKAN actions are called. A catalogue is never trusted to
// provide arbitrary fetch destinations, including on the publisher's host.
var ckanSites = map[string]string{
	"valencia":  "https://opendata.vlci.valencia.es",
	"renfe":     "https://data.renfe.com",
	"cnmc":      "https://catalogodatos.cnmc.es",
	"barcelona": "https://opendata-ajuntament.barcelona.cat/data",
	"port":      "https://opendata.portdebarcelona.cat",
	"aoc":       "https://dadesobertes.seu-e.cat",
	"reus":      "https://opendata.reus.cat",
	"girona":    "https://terra.girona.cat/opendata",
}
var (
	ckanName = regexp.MustCompile(`^[a-z0-9_][a-z0-9_-]{1,149}$`)
	ckanUUID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
)

type ckanResource struct {
	ID, Name, URL, Format string
	TokenRequired         json.RawMessage `json:"token_required"`
	Active                bool            `json:"datastore_active"`
}
type ckanPackage struct {
	ID, Name, Title string
	License         string `json:"license_title"`
	LicenseID       string `json:"license_id"`
	Updated         string `json:"metadata_modified"`
	Organization    struct{ Title string }
	Resources       []ckanResource
}

func (r ckanResource) mode(portal, dataset string) string {
	if portal == "renfe" {
		if mode := renfeRTMode(dataset, r); mode != "" {
			return mode
		}
		if _, registered := rtSpec(portal, dataset); registered {
			return "metadata"
		}
	}
	if r.Active {
		return "ckan_datastore"
	}
	format := strings.ToLower(strings.TrimSpace(r.Format))
	switch format {
	case "csv", "tsv", "text/csv":
		format = "csv"
	case "json", "application/json":
		format = "json"
	case "geojson", "application/geo+json":
		format = "geojson"
	default:
		return "metadata"
	}
	if portal == "valencia" && format == "geojson" && valenciaMapURL.MatchString(r.URL) {
		return "arcgis_geojson"
	}
	u, err := url.Parse(r.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(r.URL) > 2048 ||
		path.Clean(u.Path) != u.Path || strings.ContainsAny(u.Path, "%\\\x00\r\n?#") || strings.Contains(strings.ToLower(r.URL), "%2f") {
		return "metadata"
	}
	if portal == "valencia" && format == "csv" && valenciaCSV(r.URL) {
		return format
	}
	// The main portals publish files under paths that bind both IDs.
	root := ckanSites[portal] + "/dataset/" + dataset + "/resource/" + r.ID + "/download"
	if r.URL == root || strings.HasPrefix(r.URL, root+"/") {
		return format
	}
	// Legacy Girona CKAN has no DataStore. Older CSVs live in CKAN
	// storage, while current municipal exports use a dedicated static CDN.
	if format == "csv" && strings.HasSuffix(strings.ToLower(u.Path), ".csv") {
		if (portal == "girona" && (strings.HasPrefix(r.URL, "https://terra.girona.cat/opendata/storage/f/") || strings.HasPrefix(r.URL, "https://cdn.girona.cat/umat/"))) ||
			(portal == "aoc" && strings.HasPrefix(r.URL, "https://dadesobertes.seu-e.cat/csv/")) {
			return format
		}
	}
	return "metadata"
}

func (p ckanPackage) dataset(portal string) (Dataset, error) {
	if !ckanUUID.MatchString(p.ID) || !ckanName.MatchString(p.Name) || p.Title == "" || len(p.Title) > 2048 || p.Resources == nil {
		return Dataset{}, fail("schema_changed", "invalid CKAN package metadata")
	}
	d := Dataset{ID: p.ID, Title: p.Title, URL: ckanSites[portal] + "/dataset/" + p.Name, Publisher: p.Organization.Title, License: p.License, Updated: p.Updated}
	if d.License == "" {
		d.License = p.LicenseID
	}
	seen := map[string]bool{}
	for _, r := range p.Resources {
		if !ckanUUID.MatchString(r.ID) || seen[r.ID] {
			return Dataset{}, fail("schema_changed", "invalid or repeated CKAN resource ID")
		}
		seen[r.ID] = true
		d.Resources = append(d.Resources, Resource{ID: r.ID, Name: r.Name, Format: r.Format, Mode: r.mode(portal, p.ID)})
	}
	return d, nil
}

// The two verified CKAN download URLs respond with 302 to static files.
// Construct the known publisher endpoints directly. Keep generic redirects
// disabled, including arbitrary locations supplied in package metadata.
// https://opendata-ajuntament.barcelona.cat/data/dataset/20170706-districtes-barris
// Accessed 2026-12-23.
func ckanFileURL(portal, dataset string, r ckanResource) string {
	if portal == "barcelona" && dataset == "808daafa-d9ce-48c0-925a-fa5afdb1ed41" && r.mode(portal, dataset) == "json" {
		name := map[string]string{
			"5f8974a7-7937-4b50-acbc-89204d570df9": "BarcelonaCiutat_Districtes.json",
			"75197dfe-0306-4c5e-9643-34948af07fb6": "BarcelonaCiutat_Barris.json",
		}[r.ID]
		if name != "" && name == r.Name {
			return "https://opendata-ajuntament.barcelona.cat/resources/bcn/EstadisticaUnitatsAdministratives/" + name
		}
	}
	return r.URL
}

func ckan(ctx context.Context, op string, q Request, fetch Fetch) (Result, error) {
	site, ok := ckanSites[q.Portal]
	if !ok {
		return Result{}, fail("invalid_request", "unknown CKAN portal")
	}
	api := site + "/api/3/action/"
	if op == "search" {
		// Avoid exposing unrestricted Solr expressions through the keyword box.
		if strings.ContainsAny(q.Query, `:{}[]()^"!~*?\|&`) {
			return Result{}, fail("invalid_request", "expected plain CKAN keywords")
		}
		args := url.Values{"rows": {strconv.Itoa(q.Limit)}, "start": {strconv.Itoa(q.Offset)}, "sort": {"name asc"}}
		if q.Query != "" {
			args.Set("q", q.Query)
		}
		var page struct {
			Count   *int
			Results []ckanPackage
		}
		if err := ckanRead(ctx, fetch, api+"package_search?"+args.Encode(), &page); err != nil {
			return Result{}, err
		}
		if page.Count == nil || *page.Count < 0 || page.Results == nil || len(page.Results) != min(q.Limit, max(0, *page.Count-q.Offset)) {
			return Result{}, fail("schema_changed", "invalid CKAN search page")
		}
		out := Result{Mode: "metadata", Datasets: []Dataset{}, Total: page.Count, More: q.Offset+len(page.Results) < *page.Count}
		seen := map[string]bool{}
		for _, p := range page.Results {
			d, err := p.dataset(q.Portal)
			if err != nil {
				return Result{}, err
			}
			if seen[d.ID] {
				return Result{}, fail("schema_changed", "duplicate CKAN package")
			}
			seen[d.ID] = true
			out.Datasets = append(out.Datasets, d)
		}
		return out, nil
	}
	if op != "describe" && op != "query" {
		return Result{}, fail("invalid_request", "unsupported CKAN operation")
	}
	if !ckanName.MatchString(q.DatasetID) || q.ResourceID != "" && !ckanUUID.MatchString(q.ResourceID) {
		return Result{}, fail("invalid_request", "expected a CKAN package ID or slug and an optional resource UUID")
	}
	var p ckanPackage
	if err := ckanRead(ctx, fetch, api+"package_show?id="+q.DatasetID, &p); err != nil {
		return Result{}, err
	}
	d, err := p.dataset(q.Portal)
	if err != nil {
		return Result{}, err
	}
	if p.ID != q.DatasetID && p.Name != q.DatasetID {
		return Result{}, fail("schema_changed", "CKAN returned another package")
	}
	spec, realtime := rtSpec(q.Portal, p.ID)
	if realtime && q.ResourceID == "" && op == "query" {
		q.ResourceID = spec.ResourceID
	}
	if op == "describe" && q.ResourceID == "" {
		n := len(d.Resources)
		var more bool
		d.Resources, more = slicePage(d.Resources, q)
		return Result{Datasets: []Dataset{d}, Mode: "metadata", Total: count(n), More: more}, nil
	}
	if q.ResourceID == "" {
		if len(d.Resources) != 1 {
			return Result{}, fail("invalid_request", "select a CKAN resource_id from describe before querying this package")
		}
		q.ResourceID = d.Resources[0].ID
	}
	for i, r := range p.Resources {
		if r.ID != q.ResourceID {
			continue
		}
		var out Result
		resource := d.Resources[i]
		read := q
		if op == "describe" {
			read.Limit = 0
			read.Offset = 0
		}
		switch resource.Mode {
		case "metadata":
			return Result{}, fail("unsupported_format", "CKAN resource has no active DataStore or supported public file URL")
		case "gtfs_rt_pb", "gtfs_rt_json":
			if !realtime {
				return Result{}, fail("unsupported_endpoint", "unknown Renfe feed")
			}
			if op == "describe" {
				out.Datasets = []Dataset{{Fields: rtFields(spec.Kind)}}
				out.Mode = resource.Mode
				break
			}
			encoding := "protobuf"
			if resource.Mode == "gtfs_rt_json" {
				encoding = "json"
			}
			out, err = rtFetch(ctx, fetch, r.URL, encoding, spec, read)
		case "ckan_datastore":
			out, err = ckanRows(ctx, fetch, api, read)
		case "arcgis_geojson":
			out, err = valenciaMapRows(ctx, fetch, r.URL, read)
		default:
			var raw []byte
			// Girona's legacy storage paths percent-escape the time colons.
			// Normalize only after checking host, prefix and decoded path.
			u, _ := url.Parse(ckanFileURL(q.Portal, p.ID, r))
			u.RawPath = ""
			raw, err = fetch(context.WithValue(ctx, fileRouteKey{}, r), u.String())
			if err == nil {
				out, err = ckanFileRows(raw, p.ID, r, read)
			}
		}
		if err != nil {
			return Result{}, err
		}
		d.Fields = out.Datasets[0].Fields
		d.Resources = []Resource{resource}
		out.Datasets = []Dataset{d}
		if op == "describe" {
			out.Rows = nil
			out.Total = count(len(d.Fields))
			out.Datasets[0].Fields, out.More = slicePage(d.Fields, q)
		}
		return out, nil
	}
	return Result{}, fail("invalid_request", "resource_id does not belong to this CKAN package")
}

func ckanRead(ctx context.Context, fetch Fetch, raw string, target any) error {
	data, err := fetch(ctx, raw)
	if err != nil {
		return err
	}
	var envelope struct {
		Success bool
		Result  json.RawMessage
	}
	unique := tabular.UniqueJSON
	if _, ok := target.(*ckanDataStorePage); ok {
		unique = func(raw []byte) bool {
			return tabular.UniqueRecordJSON(raw, "result", "records")
		}
	}
	if !unique(data) || json.Unmarshal(data, &envelope) != nil || !envelope.Success {
		return fail("schema_changed", "invalid or unsuccessful CKAN response")
	}
	decoder := json.NewDecoder(bytes.NewReader(envelope.Result))
	decoder.UseNumber()
	if decoder.Decode(target) != nil {
		return fail("schema_changed", "invalid CKAN result")
	}
	return nil
}

// RECORDS are maps with exact publisher field IDs. Keep all other keys
// case-insensitively unique before decoding them into Go structs.
type ckanDataStorePage struct {
	ResourceID    string `json:"resource_id"`
	Total         *int
	Estimated     bool `json:"total_was_estimated"`
	Truncated     bool `json:"records_truncated"`
	Offset, Limit *int
	Fields        []struct{ ID, Type string }
	Records       []map[string]any
}

func ckanRows(ctx context.Context, fetch Fetch, api string, q Request) (Result, error) {
	args := url.Values{"limit": {strconv.Itoa(q.Limit)}, "offset": {strconv.Itoa(q.Offset)}, "resource_id": {q.ResourceID}, "sort": {"_id asc"}}
	if len(q.Filters) > 0 {
		filters, err := json.Marshal(q.Filters)
		if err != nil {
			return Result{}, fail("invalid_request", "invalid CKAN filters")
		}
		args.Set("filters", string(filters))
	}
	var result ckanDataStorePage
	if err := ckanRead(ctx, fetch, api+"datastore_search?"+args.Encode(), &result); err != nil {
		return Result{}, err
	}
	if result.ResourceID != q.ResourceID || result.Records == nil || len(result.Records) > q.Limit || result.Truncated || len(result.Fields) == 0 ||
		result.Offset == nil || *result.Offset != q.Offset || result.Limit == nil || *result.Limit != q.Limit || q.Limit != 0 && (result.Total == nil || *result.Total < 0) {
		return Result{}, fail("schema_changed", "invalid or truncated CKAN DataStore page")
	}
	var fields []Field
	columns := map[string]bool{}
	for _, f := range result.Fields {
		columns[f.ID] = true
		fields = append(fields, Field{Name: f.ID, Type: f.Type})
	}
	for _, row := range result.Records {
		if len(row) != len(columns) {
			return Result{}, fail("schema_changed", "incomplete CKAN DataStore record")
		}
		for name := range row {
			if !columns[name] {
				return Result{}, fail("schema_changed", "unknown column in CKAN record")
			}
		}
	}
	// The server already applied pagination and equality filters. Verify
	// all returned matches before projecting columns. Never filter a page
	// locally and then present the server's unfiltered total as a match count.
	qLocal := q
	qLocal.Offset = 0
	out, err := pageRows(result.Records, fields, qLocal)
	if err != nil {
		return Result{}, err
	}
	if len(out.Rows) != len(result.Records) {
		return Result{}, fail("schema_changed", "CKAN records violate requested exact filters")
	}
	out.Datasets = []Dataset{{Fields: fields}}
	out.Mode = "ckan_datastore"
	if q.Limit == 0 {
		return out, nil
	}
	out.Total = result.Total
	out.More = q.Offset+len(out.Rows) < *result.Total
	if result.Estimated {
		out.Total = nil
		out.More = len(out.Rows) == q.Limit
		out.Note = "CKAN estimated the total. The next page may be empty."
	} else if len(out.Rows) != min(q.Limit, max(0, *result.Total-q.Offset)) {
		return Result{}, fail("schema_changed", "CKAN record count disagrees with page")
	}
	return out, nil
}

// These Barcelona JSON resources expose named record lists within a
// document. Never guess a list or promote envelope metadata to row fields.
// Leave nested station, port and tariff attributes intact.
func ckanFileRows(raw []byte, dataset string, r ckanResource, q Request) (Result, error) {
	if q.Portal != "barcelona" || r.mode(q.Portal, dataset) != "json" || bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		return fileRows(raw, r.Format, q)
	}
	var keys []string
	switch dataset + "/" + r.ID {
	case "61736e58-fa50-48f1-812e-6bab525fc1d2/77fa0d21-f27d-451f-9afb-68230ba03f59",
		"5ce8ae43-784b-4c3e-baa3-38f9d6a735ff/1a1fd056-3a91-4626-9d42-e3f007dbddbe":
		keys = []string{"Seleccions"}
	case "c85fbdee-2964-4f59-8cf6-ed56da9cd205/ea5ad312-e580-4c17-8186-c30df1a7e9bf":
		keys = []string{"authentication_methods"}
	case "a2bd4c83-d024-4d78-8436-040ef996cf7f/ada4c823-9566-477d-9362-7b15e7d38189",
		"8cdafa08-d378-4bf1-aad4-fafffe815940/9febc26f-d6a7-45f2-8f73-f529ba4da930":
		keys = []string{"locations"}
	case "ee7ea708-d341-4f1c-bb2e-14199c197435/5c0dd0e5-158c-45e2-bc78-22c32c9ed6b0":
		keys = []string{"result", "ListaDUMS", "ZonaDUM"}
	default:
		return fileRows(raw, r.Format, q)
	}
	if !tabular.UniqueJSON(raw) {
		return Result{}, fail("schema_changed", "invalid JSON or repeated keys")
	}
	for _, key := range keys {
		var m map[string]json.RawMessage
		if json.Unmarshal(raw, &m) != nil || m[key] == nil {
			return Result{}, fail("schema_changed", "missing named Barcelona record list")
		}
		raw = m[key]
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) {
		return Result{}, fail("schema_changed", "expected an array of Barcelona records")
	}
	out, err := fileRows(raw, "json", q)
	out.Note = "Rows from " + strings.Join(keys, ".") + ". Envelope attributes are excluded."
	return out, err
}
