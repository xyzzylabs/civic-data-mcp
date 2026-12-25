package portals

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
)

// The DCAT export includes static files, API endpoints and landing pages.
// A resource key binds the advertised format and URL, never its position.
const dibaCatalog = "https://dadesobertes.diba.cat/data.json"
const dibaREST = "https://do.diba.cat/api/dataset/"

type dibaPackage struct {
	Identifier, Title, License, Modified string
	Publisher                            struct{ Name string }
	Keyword                              []string
	Distribution                         []struct{ Title, Format, AccessURL, DownloadURL string }
}
type dibaSource struct {
	Resource
	raw string
}

var (
	dibaUUID      = regexp.MustCompile("^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$")
	dibaKey       = regexp.MustCompile("^[a-f0-9]{24}$")
	dibaRESTURL   = regexp.MustCompile(`^https://do\.diba\.cat/api/dataset/([a-z0-9_]+)(?:/pag-ini/1/pag-fi/100)?(?:/format/json)(?:/pag-ini/1/pag-fi/100)?/?$`)
	dibaFileURL   = regexp.MustCompile(`^https://(?:dadesobertes\.diba\.cat/sites/default/files/public/recursos/files/[A-Za-z0-9_-]+\.(?:csv|json)|incendis\.diba\.cat/fitxers/DadesObertes/json/[A-Za-z0-9_-]+\.json|media-do\.diba\.cat/(?:qualitat-aigua-consum/qualitat-aigua-consum-[0-9]+|xam/[0-9]+/(?:inventari|quadre)-[0-9]+)\.csv)$`)
	dibaGISURL    = regexp.MustCompile(`^https://gissrv\.diba\.cat/arcgis/rest/services/[A-Za-z0-9_]+/[A-Za-z0-9_]+/MapServer/[0-9]+/query$`)
	dibaCIDOURL   = regexp.MustCompile(`^https://api\.diba\.cat/dadesobertes/cido/v1/(?:contractacions|convenis|normatives-locals|oposicions|subvencions|(?:beneficiaris|institucions|materies)/[0-9]+/[a-z-]+)$`)
	dibaCIDOKey   = regexp.MustCompile(`^filter\[[A-Za-z.-]+\](?:\[(?:GT|NEQ)\])?$`)
	dibaCIDOValue = regexp.MustCompile(`^(?:[0-9]+(?:,[0-9]+)*|true|false)$`)
	dibaName      = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)
	dibaValue     = regexp.MustCompile(`^[\p{L}\p{N}_ '’-]+$`)
)

// Regenerate URLs from narrow route templates before making any request.
// Only fixed catalogue filters may be used for a CIDO distribution.
func dibaRoute(raw, format string) (string, string) {
	// Published exports in https://dadesobertes.diba.cat/data.json,
	// accessed 2026-12-23. Preserve the exact dataset selection.
	if format == "CSV" {
		switch raw {
		case "https://opendata.diba.cat/export?dataset=dades_portals",
			"https://opendata.diba.cat/export?dataset=actes_politics_municipals",
			"https://opendata.diba.cat/export?dataset=actes_politics_municipals_historic",
			"https://opendata.diba.cat/export?dataset=grups_interes_municipals":
			return "csv", raw
		}
	}
	if dibaFileURL.MatchString(raw) && (format == "CSV" || format == "JSON") && strings.HasSuffix(raw, "."+strings.ToLower(format)) {
		return strings.ToLower(format), raw
	}
	if format == "JSON" {
		if m := dibaRESTURL.FindStringSubmatch(raw); m != nil {
			return "diba_rest", m[1]
		}
		base, args, ok := strings.Cut(raw, "?")
		q, err := url.ParseQuery(args)
		if !ok || err != nil {
			return "metadata", ""
		}
		if dibaGISURL.MatchString(base) && dibaAllAttributes(q) {
			return "diba_arcgis", base + "?where=1%3D1&outFields=*&returnGeometry=false&f=json"
		}
		if dibaCIDOURL.MatchString(base) && len(q["sort"]) == 1 && q.Get("sort") == "-maxDataPublicacioDocument" {
			for k, vs := range q {
				if k == "sort" {
					continue
				}
				if !dibaCIDOKey.MatchString(k) {
					return "metadata", ""
				}
				for _, v := range vs {
					if !dibaCIDOValue.MatchString(v) {
						return "metadata", ""
					}
				}
			}
			return "diba_cido", base + "?" + q.Encode()
		}
	}
	return "metadata", ""
}

// Ignore optional display parameters. Never broaden a publisher selection by
// silently dropping a nonempty spatial, time or attribute constraint.
func dibaAllAttributes(q url.Values) bool {
	if q.Get("where") != "1=1" || q.Get("outFields") != "*" {
		return false
	}
	for k, values := range q {
		if len(values) != 1 {
			return false
		}
		v := values[0]
		if v == "" {
			continue
		}
		switch k {
		case "where", "outFields", "returnGeometry", "returnTrueCurves", "returnZ", "returnM", "geometryType", "featureEncoding", "spatialRel", "units":
		case "returnIdsOnly", "returnCountOnly", "returnDistinctValues", "returnExtentOnly":
			if v != "false" {
				return false
			}
		case "f":
			if v != "json" && v != "pjson" {
				return false
			}
		default:
			return false
		}
	}
	return true
}
func (p dibaPackage) describe() (Dataset, []dibaSource) {
	d := Dataset{ID: p.Identifier, Title: strings.TrimSpace(html.UnescapeString(p.Title)), URL: dibaCatalog, Publisher: html.UnescapeString(p.Publisher.Name), License: p.License, Updated: p.Modified}
	var sources []dibaSource
	seen := map[string]bool{}
	for _, dist := range p.Distribution {
		raw := dist.DownloadURL
		if raw == "" {
			raw = dist.AccessURL
		}
		raw = html.UnescapeString(raw)
		format := strings.ToUpper(strings.TrimSpace(dist.Format))
		key := snapshot.Hash([]byte(format + "\n" + raw))[:24]
		if seen[key] {
			continue
		}
		seen[key] = true
		mode, route := dibaRoute(raw, format)
		resource := Resource{ID: key, Format: format, Name: strings.TrimSpace(html.UnescapeString(dist.Title)), Mode: mode}
		d.Resources = append(d.Resources, resource)
		if mode != "metadata" {
			sources = append(sources, dibaSource{resource, route})
		}
	}
	return d, sources
}
func diba(ctx context.Context, op string, q Request, fetch Fetch) (Result, error) {
	var out Result
	if op != "search" && (!dibaUUID.MatchString(q.DatasetID) || q.ResourceID != "" && !dibaKey.MatchString(q.ResourceID)) {
		return out, fail("invalid_request", "expected a DIBA dataset UUID and optional resource_id from the catalogue")
	}
	b, err := fetch(ctx, dibaCatalog)
	if err != nil {
		return out, err
	}
	var c struct{ Dataset []dibaPackage }
	if dibaDecode(b, &c) != nil || len(c.Dataset) == 0 {
		return out, fail("schema_changed", "invalid Diputació de Barcelona DCAT catalogue")
	}
	seen := map[string]bool{}
	for _, p := range c.Dataset {
		if !dibaUUID.MatchString(p.Identifier) || seen[p.Identifier] || strings.TrimSpace(p.Title) == "" {
			return out, fail("schema_changed", "missing or duplicate DIBA dataset")
		}
		seen[p.Identifier] = true
	}
	if op == "search" {
		out.Mode = "metadata"
		out.Datasets = []Dataset{}
		key := strings.ToLower(strings.TrimSpace(q.Query))
		n := 0
		for _, p := range c.Dataset {
			text := html.UnescapeString(p.Title + " " + p.Identifier + " " + p.Publisher.Name + " " + strings.Join(p.Keyword, " "))
			if !strings.Contains(strings.ToLower(text), key) {
				continue
			}
			if n >= q.Offset && len(out.Datasets) < q.Limit {
				d, _ := p.describe()
				out.Datasets = append(out.Datasets, d)
			}
			n++
		}
		out.Total = count(n)
		out.More = n > q.Offset+len(out.Datasets)
		return out, nil
	}
	for _, p := range c.Dataset {
		if p.Identifier != q.DatasetID {
			continue
		}
		d, sources := p.describe()
		if op == "describe" && q.ResourceID == "" {
			n := len(d.Resources)
			page, more := slicePage(d.Resources, q)
			d.Resources = page
			return Result{Datasets: []Dataset{d}, Mode: "metadata", Total: count(n), More: more}, nil
		}
		if q.ResourceID == "" && len(sources) > 1 {
			return out, fail("invalid_request", "select a DIBA resource_id from the available distributions")
		}
		for _, s := range sources {
			if q.ResourceID != "" && s.ID != q.ResourceID {
				continue
			}
			read := q
			if op == "describe" {
				read.Offset = 0
				read.Limit = 1
			}
			out, err = dibaRead(ctx, read, s, fetch)
			if err != nil {
				return Result{}, err
			}
			if len(out.Datasets) > 0 {
				d.Fields = out.Datasets[0].Fields
			}
			d.Resources = []Resource{s.Resource}
			out.Mode = s.Mode
			if s.Mode == "diba_rest" || s.Mode == "diba_cido" {
				out.Note = "Fields reflect the returned sample. Publisher ordering and totals can change between calls."
			}
			if s.Mode == "diba_arcgis" {
				out.Note = "ArcGIS feature attributes only. Geometry is omitted." + out.Note
			}
			out.Datasets = []Dataset{d}
			if op == "describe" {
				out.Rows = nil
				out.Total = count(len(d.Fields))
				out.Datasets[0].Fields, out.More = slicePage(d.Fields, q)
			}
			return out, nil
		}
		for _, r := range d.Resources {
			if r.ID == q.ResourceID || q.ResourceID == "" {
				return out, fail("unsupported_format", "no supported DIBA resource selected")
			}
		}
		return out, fail("invalid_request", "resource_id does not belong to this DIBA dataset")
	}
	return out, fail("not_found", "unknown DIBA dataset")
}

func dibaDecode(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if !tabular.UniqueJSON(b) || dec.Decode(v) != nil {
		return fail("schema_changed", "invalid DIBA JSON")
	}
	return nil
}
func dibaRead(ctx context.Context, q Request, s dibaSource, fetch Fetch) (Result, error) {
	switch s.Mode {
	case "diba_rest":
		return dibaMunicipal(ctx, q, s.raw, fetch)
	case "diba_cido":
		return dibaCIDO(ctx, q, s.raw, fetch)
	}
	b, err := fetch(ctx, s.raw)
	if err != nil {
		return Result{}, err
	}
	if s.Mode == "csv" && q.DatasetID == "843b4678-a905-42eb-82dc-7317c85a60dc" && s.ID == "dcb927b589a531cbcc703e6f" && s.raw == dibaPMURL {
		return dibaParticles(b, q)
	}
	if s.Mode != "diba_arcgis" {
		return fileRows(b, s.Format, q)
	}
	var obj struct {
		Features              []struct{ Attributes map[string]any }
		ExceededTransferLimit json.RawMessage
		Error                 *struct{ Code int }
	}
	if dibaDecode(b, &obj) != nil {
		return Result{}, fail("schema_changed", "invalid ArcGIS features")
	}
	// ArcGIS can return a JSON error envelope even with HTTP 200.
	if obj.Error != nil {
		if obj.Features != nil || obj.Error.Code == 0 {
			return Result{}, fail("schema_changed", "invalid ArcGIS error envelope")
		}
		switch obj.Error.Code {
		case 404:
			return Result{}, fail("not_found", "ArcGIS service or layer not found")
		case 429:
			return Result{}, fail("rate_limited", "ArcGIS rate limit reached. Retry later")
		default:
			return Result{}, fail("fetch_failed", "ArcGIS rejected the feature request")
		}
	}
	if obj.Features == nil {
		return Result{}, fail("schema_changed", "invalid ArcGIS features")
	}
	partial := false
	switch string(obj.ExceededTransferLimit) {
	case "", "false":
	case "true":
		// This route uses a fixed all-attributes request and pages locally.
		// Never filter an incomplete file or expose a short page as the end.
		if len(q.Filters) > 0 || q.Offset+q.Limit > len(obj.Features) {
			return Result{}, fail("budget_exceeded", "ArcGIS transfer limit permits only unfiltered pages within the returned prefix")
		}
		partial = true
	default:
		return Result{}, fail("schema_changed", "invalid ArcGIS transfer limit indicator")
	}
	var rows []map[string]any
	for _, f := range obj.Features {
		if f.Attributes == nil {
			return Result{}, fail("schema_changed", "missing ArcGIS attributes")
		}
		rows = append(rows, f.Attributes)
	}
	out, err := dibaRows(rows, q)
	if err != nil {
		return Result{}, err
	}
	if partial {
		// More stays true even on the last available window. profile_portal
		// and join_portals must never certify this input as complete.
		out.Total = nil
		out.More = true
		out.Note = fmt.Sprintf(" The server truncated the collection. Only the first %d features are available. Total unknown.", len(rows))
	}
	return out, nil
}

func dibaMunicipal(ctx context.Context, q Request, machine string, fetch Fetch) (Result, error) {
	keys := make([]string, 0, len(q.Filters))
	for k, v := range q.Filters {
		if !dibaName.MatchString(k) || !dibaValue.MatchString(v) {
			return Result{}, fail("invalid_request", "DIBA filters require simple field names and literal text or numbers")
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	raw := dibaREST + machine
	for _, k := range keys {
		raw += "/camp-" + k + "/" + url.PathEscape(q.Filters[k])
	}
	raw += fmt.Sprintf("/pag-ini/%d/pag-fi/%d/format/json", q.Offset+1, q.Offset+q.Limit)
	b, err := fetch(ctx, raw)
	if err != nil {
		return Result{}, err
	}
	var obj struct {
		Machinename string
		Entitats    *int
		Elements    []map[string]any
	}
	if dibaDecode(b, &obj) != nil || obj.Machinename != machine {
		return Result{}, fail("schema_changed", "invalid DIBA REST response")
	}
	return dibaPage(q, obj.Elements, obj.Entitats)
}

func dibaCIDO(ctx context.Context, q Request, raw string, fetch Fetch) (Result, error) {
	if len(q.Filters) > 0 {
		return Result{}, fail("invalid_request", "CIDO accepts its published distribution filters only")
	}
	raw += "&page%5Blimit%5D=" + strconv.Itoa(q.Limit) + "&page%5Boffset%5D=" + strconv.Itoa(q.Offset)
	b, err := fetch(ctx, raw)
	if err != nil {
		return Result{}, err
	}
	var obj struct {
		Meta struct{ TotalResourceCount *int }
		Data []struct {
			ID         string
			Attributes map[string]any
		}
	}
	if dibaDecode(b, &obj) != nil || obj.Data == nil {
		return Result{}, fail("schema_changed", "invalid DIBA CIDO response")
	}
	rows := make([]map[string]any, 0, len(obj.Data))
	for _, r := range obj.Data {
		if r.Attributes == nil || r.ID == "" {
			return Result{}, fail("schema_changed", "missing CIDO ID or attributes")
		}
		if _, ok := r.Attributes["_id"]; ok {
			return Result{}, fail("schema_changed", "ambiguous CIDO ID")
		}
		r.Attributes["_id"] = r.ID
		rows = append(rows, r.Attributes)
	}
	return dibaPage(q, rows, obj.Meta.TotalResourceCount)
}

// Remote offsets are already applied. Validate totals and exact filters
// before projecting. Never treat a server-side fuzzy match as an exact one.
func dibaPage(q Request, rows []map[string]any, total *int) (Result, error) {
	if total == nil || *total < 0 || rows == nil || len(rows) != min(q.Limit, max(0, *total-q.Offset)) {
		return Result{}, fail("schema_changed", "DIBA page size differs from reported total")
	}
	out := Result{}
	if len(rows) > 0 {
		local := q
		local.Offset = 0
		var err error
		out, err = dibaRows(rows, local)
		if err != nil {
			return Result{}, err
		}
		if len(out.Rows) != len(rows) {
			return Result{}, fail("schema_changed", "DIBA did not honor exact filters")
		}
	}
	out.Total = total
	out.More = *total > q.Offset+len(rows)
	return out, nil
}

func dibaRows(rows []map[string]any, q Request) (Result, error) {
	keys := map[string]bool{}
	cells := 0
	for _, row := range rows {
		for k := range row {
			keys[k] = true
			cells++
		}
	}
	if len(keys) > 512 || len(rows) > 100000 || cells > 500000 {
		return Result{}, fail("budget_exceeded", "DIBA response exceeds the row, column or cell budget")
	}
	var fields []Field
	for k := range keys {
		fields = append(fields, Field{Name: k})
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
	out, err := pageRows(rows, fields, q)
	out.Datasets = []Dataset{{Fields: fields}}
	return out, err
}

const dibaPMURL = "https://dadesobertes.diba.cat/sites/default/files/public/recursos/files/dades_xarxa_manual_particules_2005-2018.csv"

// This distribution is a matrix with three header rows and a blank divider.
// Preserve one record per source date and leave the measurements as text.
func dibaParticles(b []byte, q Request) (Result, error) {
	bad := fail("schema_changed", "invalid DIBA particle matrix")
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	legacy := !utf8.Valid(b)
	if legacy {
		// Only the observed DOS Western European accents are supported.
		// Require the CP850 header markers and reject other high bytes.
		if !bytes.Contains(b, []byte("\nEstaci\xa2;")) || !bytes.Contains(b, []byte("\nPar\x85metre;")) {
			return Result{}, bad
		}
		var decoded strings.Builder
		for _, c := range b {
			switch c {
			case 0x85:
				decoded.WriteRune('à')
			case 0x8a:
				decoded.WriteRune('è')
			case 0xa1:
				decoded.WriteRune('í')
			case 0xa2:
				decoded.WriteRune('ó')
			default:
				if c >= 128 {
					return Result{}, bad
				}
				decoded.WriteByte(c)
			}
		}
		b = []byte(decoded.String())
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return Result{}, bad
	}
	r := csv.NewReader(bytes.NewReader(b))
	r.Comma = ';'
	var h [4][]string
	for i, name := range []string{"Municipi", "Estació", "Paràmetre", ""} {
		rec, err := r.Read()
		if err != nil || len(rec) < 2 || len(rec) > 512 || rec[0] != name {
			return Result{}, bad
		}
		h[i] = rec
	}
	fields := []Field{{Name: "date", Type: "date"}}
	station := regexp.MustCompile(`^.+ ([0-9]{8})$`)
	for i := 1; i < len(h[0]); i++ {
		city, site, pm := strings.TrimSpace(h[0][i]), strings.TrimSpace(h[1][i]), strings.TrimSpace(h[2][i])
		m := station.FindStringSubmatch(site)
		if city == "" || m == nil || (pm != "PM2,5" && pm != "PM10") || h[3][i] != "" {
			return Result{}, bad
		}
		name := "station_" + m[1] + "_" + strings.ReplaceAll(pm, ",", "_")
		fields = append(fields, Field{Name: name, Type: "text", Label: city + " · " + site + " · " + pm})
	}
	if err := checkFields(fields, q); err != nil {
		return Result{}, err
	}
	var rows []map[string]any
	last := ""
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Result{}, bad
		}
		if len(rows) >= 100000 || (len(rows)+1)*len(fields) > 500000 {
			return Result{}, fail("budget_exceeded", "DIBA particle matrix exceeds the row or cell budget")
		}
		if _, err := time.Parse(time.DateOnly, rec[0]); err != nil || rec[0] <= last {
			return Result{}, bad
		}
		last = rec[0]
		row := make(map[string]any, len(fields))
		for i, k := range fields {
			row[k.Name] = rec[i]
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return Result{}, bad
	}
	out, err := pageRows(rows, fields, q)
	if err != nil {
		return Result{}, err
	}
	out.Datasets = []Dataset{{Fields: fields}}
	out.Note = "Particle matrix. The first column holds ISO dates. Measurement field labels preserve the municipality, station and parameter."
	if legacy {
		out.Note += " Decoded a limited set of CP850 accents."
	}
	return out, nil
}
