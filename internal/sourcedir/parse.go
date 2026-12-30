// Package sourcedir recognizes publisher metadata and compares releases without
// following any publisher-controlled links or activating new connectors.
package sourcedir

import (
	"bytes"
	"encoding/json"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const maxEntries = 10000
const maxDocument = 16 << 20
const formatVersion = "source-directory/v1"

type object = map[string]any

type Row struct {
	Records              *int           `json:"-"`
	Revisions            []Revision     `json:"-"`
	Upstream             []DatasetLink  `json:"-"`
	Documentation        []TextEvidence `json:"-"`
	DocumentationLimited bool           `json:"-"`
	AccessChanged        bool           `json:"access_changed,omitempty" jsonschema:"Matched identifier with a different endpoint, route or resource descriptor."`
	access               string
	Portal               string `json:"portal"`
	Publisher            string `json:"publisher,omitempty" jsonschema:"Organization label from publisher metadata, when recognizable. An attribution or owning organization may differ from the legal publisher."`
	PublisherField       string `json:"publisher_field,omitempty" jsonschema:"Dataset metadata field supporting the organization label. Never inferred from the portal, uploader or contact details."`
	ID                   string `json:"dataset_id"`
	Title                string `json:"title"`
	API                  string `json:"api" jsonschema:"Recognized metadata family, not a promise of availability."`
	Route                string `json:"route" jsonschema:"Publisher operation, advertised distribution, inferred endpoint or index route."`
	Endpoint             string `json:"endpoint,omitempty" jsonschema:"Untrusted public reference. Never sent to a reader automatically."`
	Status               string `json:"status"`
	Resources            int    `json:"resources,omitempty"`
	SHA                  string `json:"metadata_sha256"`
	Change               string `json:"change,omitempty" jsonschema:"added, changed, unchanged or not_observed relative to a supplied baseline."`
}
type directory struct {
	family string
	total  *int
	rows   []Row
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }
func invalid(message string) error    { return fail("invalid_request", message) }
func malformed() error {
	return fail("invalid_directory", "expected a supported publisher metadata document with distinct stable identifiers")
}
func hash(value any) string { b, _ := json.Marshal(value); return snapshot.Hash(b) }
func obj(v any) object      { m, _ := v.(object); return m }
func items(v any) []any     { a, _ := v.([]any); return a }
func str(v any) string      { s, _ := v.(string); return strings.TrimSpace(s) }
func field(m object, names ...string) string {
	for _, key := range names {
		if v := str(m[key]); v != "" {
			return v
		}
		if n, ok := m[key].(json.Number); ok {
			return string(n)
		}
	}
	return ""
}
func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 400 {
		s = s[:400]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}
func count(v any) *int {
	n, ok := v.(json.Number)
	if !ok {
		return nil
	}
	i, err := strconv.Atoi(string(n))
	if err != nil || i < 0 {
		return nil
	}
	return &i
}

var dnsName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*\.[a-zA-Z]{2,63}$`)
var secretKey = regexp.MustCompile(`(?i)(auth|token|key|secret|passwd|passw|credential|signature|^sig$|session|cookie)`)

// Metadata links are suggestions only. Drop non-HTTPS and credentialed links.
// The operator fetch command additionally checks resolved addresses at dial time.
func reference(s string) string {
	if s == "" || len(s) > 1536 || strings.ContainsAny(s, "\\\r\n\t ") {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" || u.Host != u.Hostname() || !dnsName.MatchString(u.Hostname()) || net.ParseIP(u.Hostname()) != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range []string{".internal", ".local", ".localhost", ".lan", ".home.arpa", ".onion"} {
		if strings.HasSuffix(host, suffix) {
			return ""
		}
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return ""
	}
	for k := range q {
		if secretKey.MatchString(k) {
			return ""
		}
	}
	return s
}
func firstURL(m object, keys ...string) string {
	for _, key := range keys {
		if u := reference(str(m[key])); u != "" {
			return u
		}
	}
	return ""
}
func schemaTitle(m object) string {
	if s := field(m, "title", "name", "summary", "operationId", "dct:title"); s != "" {
		return s
	}
	return field(obj(m["title"]), "en", "ca", "es", "fr")
}

// Ignore volatile descriptive fields when identifying changes to access.
// Hash resource identities in sorted order so publisher ordering alone
// cannot create a new API signal.
func accessDigest(row Row, metadata object) string {
	if row.API == "openapi" {
		return hash([]any{row.API, row.Route, row.Endpoint, metadata["requirements"]})
	}
	keys := []string{}
	if row.API == "ogc_collections" {
		for _, v := range items(metadata["links"]) {
			l := obj(v)
			if ref := firstURL(l, "href"); field(l, "rel") == "items" && ref != "" {
				keys = append(keys, hash([]string{ref, field(l, "type")}))
			}
		}
	}
	for _, name := range []string{"resources", "distribution"} {
		for _, v := range items(metadata[name]) {
			m := obj(v)
			keys = append(keys, hash([]any{field(m, "id", "identifier"), field(m, "format", "mediaType"), m["datastore_active"], firstURL(m, "url", "accessURL", "accessUrl"), firstURL(m, "downloadURL", "downloadUrl")}))
		}
	}
	slices.Sort(keys)
	return hash([]any{row.API, row.Route, row.Endpoint, keys})
}

// Operation and path servers override the shared root server, even if a
// selected URL cannot be used. Evaluate the root only once per document.
func server(scope object, origin, fallback string) string {
	servers := items(scope["servers"])
	if len(servers) == 0 {
		return fallback
	}
	raw := field(obj(servers[0]), "url")
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		raw = origin + raw
	}
	return reference(raw)
}

// Security alternatives and scopes have set semantics. Only use schemes
// referenced by this operation. References are never dereferenced over HTTP.
func securityDigest(rules any, schemes map[string]string) string {
	var options []string
	for _, v := range items(rules) {
		var required []string
		for name, val := range obj(v) {
			var scopes []string
			for _, scope := range items(val) {
				scopes = append(scopes, str(scope))
			}
			slices.Sort(scopes)
			required = append(required, hash([]any{name, schemes[name], scopes}))
		}
		slices.Sort(required)
		options = append(options, hash(required))
	}
	slices.Sort(options)
	return hash(options)
}

type parameter struct{ key, digest string }

func param(m object) parameter {
	key := hash([]any{m["in"], m["name"]})
	if ref := field(m, "$ref"); ref != "" {
		key = hash(ref)
	}
	required, _ := m["required"].(bool)
	return parameter{key, hash([]any{required, m["schema"], m["type"], m["format"], m["style"], m["explode"], m["content"]})}
}

// Each GET can override a parameter inherited from its path by location
// and name. Store fixed-size keys and values for shared local definitions.
func requirements(path, op object, security string, schemes map[string]string, refs map[string]parameter) string {
	if rules, ok := op["security"]; ok {
		security = securityDigest(rules, schemes)
	}
	params := map[string]string{}
	for _, scope := range []object{path, op} {
		for _, raw := range items(scope["parameters"]) {
			m := obj(raw)
			p, ok := refs[field(m, "$ref")]
			if !ok {
				p = param(m)
			}
			params[p.key] = p.digest
		}
	}
	return hash([]any{security, params})
}

func parse(source string, b []byte) (directory, error) {
	return parseDirectory(source, b, false)
}

func parseDirectory(source string, b []byte, withDocs bool) (directory, error) {
	var d directory
	if len(b) == 0 || len(b) > maxDocument || !jsoncheck.UniqueJSON(b) || reference(source) == "" {
		return d, malformed()
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var root object
	if dec.Decode(&root) != nil || root == nil {
		return d, malformed()
	}
	u, _ := url.Parse(source)
	origin := "https://" + u.Host
	path := strings.TrimSuffix(u.Path, "/")
	portal := strings.ToLower(u.Host)
	seen := map[string]bool{}
	add := func(id, title, route, link string, n int, meta any) error {
		if id == "" || len(id) > 512 || (strings.Contains(id, "://") && strings.ContainsAny(id, "?@")) || strings.ContainsAny(id, "\x00\r\n\t") || seen[id] {
			return malformed()
		}
		if len(d.rows) >= maxEntries {
			return fail("budget_exceeded", "directory has more than 10000 entries")
		}
		seen[id] = true
		if title == "" {
			title = id
		}
		r := Row{Portal: portal, ID: id, Title: short(title), API: d.family, Route: route, Endpoint: reference(link), Status: "metadata_only", Resources: n, SHA: hash(meta)}
		r.Publisher, r.PublisherField = publisher(d.family, obj(meta))
		r.access = accessDigest(r, obj(meta))
		if withDocs {
			r.readDocumentation(obj(meta))
			r.readRevisions(obj(meta))
		}
		d.rows = append(d.rows, r)
		return nil
	}
	var rows []any
	switch {
	case isDatosIndex(portal, u.Path):
		d.family = "datos_gob_es_sparql"
		var ok bool
		rows, ok = datosDatasetBindings(root)
		if !ok {
			return d, malformed()
		}
	case str(root["openapi"]) != "" || str(root["swagger"]) != "":
		d.family = "openapi"
		paths := obj(root["paths"])
		if paths == nil || len(paths) > maxEntries {
			return d, malformed()
		}
		components := obj(root["components"])
		schemeDefs := obj(components["securitySchemes"])
		paramDefs, prefix := obj(components["parameters"]), "#/components/parameters/"
		rootBase := ""
		if str(root["swagger"]) == "2.0" {
			schemeDefs = obj(root["securityDefinitions"])
			paramDefs, prefix = obj(root["parameters"]), "#/parameters/"
			if str(root["host"]) != "" && slices.Contains(items(root["schemes"]), any("https")) {
				rootBase = reference("https://" + str(root["host"]) + str(root["basePath"]))
			}
		}
		rootBase = server(root, origin, rootBase)
		schemes := map[string]string{}
		for name, raw := range schemeDefs {
			scheme := obj(raw)
			schemes[name] = hash([]any{
				scheme["$ref"], scheme["type"], scheme["scheme"], scheme["name"], scheme["in"],
				scheme["openIdConnectUrl"], scheme["flows"], scheme["flow"], scheme["authorizationUrl"], scheme["tokenUrl"],
			})
		}
		security := securityDigest(root["security"], schemes)
		refs := map[string]parameter{}
		for name, raw := range paramDefs {
			refs[prefix+name] = param(obj(raw))
		}
		for route, v := range paths {
			m := obj(obj(v)["get"])
			if m == nil {
				continue
			}
			if !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") || strings.ContainsAny(route, "?#") {
				return d, malformed()
			}
			base := server(m, origin, server(obj(v), origin, rootBase))
			req := requirements(obj(v), m, security, schemes, refs)
			link := ""
			if base != "" && !strings.ContainsAny(base, "?{}") {
				link = strings.TrimRight(base, "/") + route
			}
			meta := object{"base": base, "route": route, "operation": m, "parameters": obj(v)["parameters"], "requirements": req}
			if err := add("GET "+route, schemaTitle(m), "get_operation", link, 0, meta); err != nil {
				return d, err
			}
		}
	case root["success"] == true && items(obj(root["result"])["results"]) != nil:
		d.family = "ckan"
		rows = items(obj(root["result"])["results"])
		d.total = count(obj(root["result"])["count"])
	case items(root["results"]) != nil && root["resultSetSize"] != nil:
		d.family = "socrata"
		rows = items(root["results"])
		d.total = count(root["resultSetSize"])
	case items(root["results"]) != nil && root["total_count"] != nil:
		d.family = "opendatasoft"
		rows = items(root["results"])
		d.total = count(root["total_count"])
	case items(root["dataset"]) != nil:
		d.family = "dcat"
		rows = items(root["dataset"])
	case items(root["collections"]) != nil:
		d.family = "ogc_collections"
		rows = items(root["collections"])
	default:
		return d, malformed()
	}
	if (d.family == "opendatasoft" || d.family == "ckan" || d.family == "socrata") && d.total == nil || (d.total != nil && *d.total < len(rows)) || len(rows) > maxEntries {
		return d, malformed()
	}
	for _, raw := range rows {
		m := obj(raw)
		id := field(m, "id", "identifier", "@id")
		title := schemaTitle(m)
		route := "metadata"
		link := ""
		n := 0
		switch d.family {
		case "datos_gob_es_sparql":
			// The dataset URI is a catalogue record, never the download URL.
			link = field(obj(m["dataset"]), "value")
			id = strings.TrimPrefix(link, datosDatasetPrefix)
			title = field(obj(m["title"]), "value")
			route = "catalogue_record"
		case "ckan":
			n = len(items(m["resources"]))
			if site, ok := strings.CutSuffix(path, "/api/3/action/package_search"); ok && id != "" {
				route = "package_show"
				link = origin + site + "/api/3/action/package_show?id=" + url.QueryEscape(id)
			}
		case "opendatasoft":
			id = field(m, "dataset_id")
			title = schemaTitle(obj(obj(m["metas"])["default"]))
			if strings.HasSuffix(path, "/catalog/datasets") {
				route = "records_candidate"
				link = origin + path + "/" + url.PathEscape(id) + "/records"
			}
		case "socrata":
			r := obj(m["resource"])
			id = field(r, "id")
			title = schemaTitle(r)
			if raw := firstURL(m, "permalink"); raw != "" && field(r, "type") == "dataset" {
				p, _ := url.Parse(raw)
				route = "soda_candidate"
				link = "https://" + p.Host + "/resource/" + url.PathEscape(id) + ".json"
			}
		case "dcat":
			if id == "" {
				id = field(m, "landingPage")
			}
			distributions := items(m["distribution"])
			n = len(distributions)
			for _, item := range distributions {
				dist := obj(item)
				if ref := firstURL(dist, "accessURL", "accessUrl"); ref != "" && (route != "advertised_access" || ref < link) {
					link = ref
					route = "advertised_access"
				}
				if ref := firstURL(dist, "downloadURL", "downloadUrl"); ref != "" && route != "advertised_access" && (link == "" || ref < link) {
					link = ref
					route = "advertised_download"
				}
			}
		case "ogc_collections":
			for _, item := range items(m["links"]) {
				l := obj(item)
				if field(l, "rel") == "items" {
					if ref := firstURL(l, "href"); ref != "" && (link == "" || ref < link) {
						link = ref
						route = "advertised_items"
					}
				}
			}
		}
		if err := add(id, title, route, link, n, raw); err != nil {
			return d, err
		}
	}
	slices.SortFunc(d.rows, func(a, b Row) int { return strings.Compare(a.ID, b.ID) })
	return d, nil
}
