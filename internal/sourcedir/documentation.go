package sourcedir

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// TextEvidence is internal, untrusted metadata. Field is relative to the
// dataset or operation selected by Row.ID. Column is empty for dataset prose.
// Callers can cite the exact normalized text by digest and UTF-8 byte range.
type TextEvidence struct {
	Field  string
	Text   string
	Column string
}

const (
	maxDocParts   = 256
	maxDocText    = 64 << 10
	maxDocField   = 128 << 10
	maxDocColumns = 1024
)

var numberedColumn = regexp.MustCompile("^[*]?[0-9]{1,3}[.]([^[:space:]].*)$")

// Read text tokens only, ignoring markup, attributes, comments and embedded
// programs. Never dereference links. Reject whole fields on malformed hidden
// sections rather than retaining a misleading prefix.
func documentationText(raw string) (string, bool) {
	if len(raw) > maxDocField {
		return "", false
	}
	if strings.ContainsAny(raw, "<&") {
		z := html.NewTokenizer(strings.NewReader(raw))
		var b strings.Builder
		var skip string
		var depth int
		for {
			kind := z.Next()
			if kind == html.ErrorToken {
				if z.Err() != io.EOF || depth != 0 {
					return "", false
				}
				break
			}
			switch kind {
			case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
				tag, _ := z.TagName()
				name := string(tag)
				if depth > 0 {
					if name == skip && kind != html.SelfClosingTagToken {
						if kind == html.StartTagToken {
							depth++
						} else {
							depth--
						}
					}
					continue
				}
				if kind != html.EndTagToken {
					switch name {
					case "script", "style", "template", "noscript", "iframe", "object", "canvas", "svg", "math", "head", "button", "textarea":
						// XML-style self-closing syntax is ambiguous for
						// non-void HTML tags, especially script elements.
						if kind == html.SelfClosingTagToken {
							return "", false
						}
						skip, depth = name, 1
					}
				}
			case html.TextToken:
				if depth == 0 {
					b.Write(z.Text())
					b.WriteByte(' ')
				}
			}
		}
		raw = b.String()
	}
	for _, r := range raw {
		if r == unicode.ReplacementChar || unicode.IsControl(r) && !unicode.IsSpace(r) || unicode.In(r, unicode.Cf) {
			return "", false
		}
	}
	return strings.Join(strings.Fields(raw), " "), true
}

type documentation struct {
	row   *Row
	bytes int
}

func (d *documentation) add(path, column string, v any) {
	raw, _ := v.(string)
	if raw == "" {
		return
	}
	if len(d.row.Documentation) >= maxDocParts {
		d.row.DocumentationLimited = true
		return
	}
	text, ok := documentationText(raw)
	if !ok || len(text) > maxDocText-d.bytes {
		d.row.DocumentationLimited = true
		return
	}
	if text == "" {
		return
	}
	d.bytes += len(text)
	d.row.Documentation = append(d.row.Documentation, TextEvidence{Field: path, Column: column, Text: text})
}

// Fixed fields and language variants only. Never traverse arbitrary metadata,
// resources, contacts or uploader profiles. Preserve conflicting translations.
func (d *documentation) localized(path, column string, v any) {
	if v == nil {
		return
	}
	if values := items(v); values != nil {
		if len(values) > 16 {
			d.row.DocumentationLimited = true
			return
		}
		for i, val := range values {
			k := fmt.Sprintf("%s[%d]", path, i)
			if m := obj(val); m != nil {
				d.add(k+".@value", column, m["@value"])
			} else {
				d.add(k, column, val)
			}
		}
		return
	}
	if m := obj(v); m != nil {
		d.add(path+".@value", column, m["@value"])
		for _, lang := range []string{"ca", "es", "en", "fr", "va", "ca-ES", "es-ES", "en-GB", "en-US", "fr-FR"} {
			d.add(path+"."+lang, column, m[lang])
		}
		return
	}
	d.add(path, column, v)
}

func (d *documentation) prose(m object, prefix string) {
	for _, key := range []string{"methodology", "method", "metodologia", "metodología", "méthodologie", "description", "abstract", "dct:description", "dct:abstract", "notes", "notes_translated", "description_translated", "dataset_fields_description"} {
		d.localized(prefix+key, "", m[key])
	}
	for _, lang := range []string{"ca", "es", "en", "fr", "va"} {
		for _, key := range []string{"description_", "notes_", "methodology_"} {
			d.add(prefix+key+lang, "", m[key+lang])
		}
	}
}

func safeColumn(s string) bool {
	if len(s) > 256 || strings.TrimSpace(s) != s || strings.ContainsAny(s, "<>@?#") || strings.Contains(s, "://") {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) || r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}

// Keep column identity exact, preserving underscores and case. A repeated
// field name can refer to multiple resources or multiple column definitions.
func (d *documentation) columns(n int, name func(int) string, emit func(int, string)) {
	if n > maxDocColumns {
		d.row.DocumentationLimited = true
		return
	}
	counts := map[string]int{}
	for i := range n {
		counts[name(i)]++
	}
	for i := range n {
		s := name(i)
		if s == "" {
			continue
		}
		if !safeColumn(s) || counts[s] != 1 {
			d.row.DocumentationLimited = true
			continue
		}
		emit(i, s)
	}
}

func (r *Row) readDocumentation(m object) {
	d := documentation{row: r}
	switch r.API {
	case "ckan":
		r.readUpstream(m)
		d.prose(m, "")
		if r.Portal != "opendata-ajuntament.barcelona.cat" {
			return
		}
		extras := items(m["extras"])
		d.columns(len(extras), func(i int) string {
			key := str(obj(extras[i])["key"])
			if col := numberedColumn.FindStringSubmatch(key); col != nil {
				return col[1]
			}
			return ""
		}, func(i int, name string) {
			d.add(fmt.Sprintf("extras[%d].value", i), name, obj(extras[i])["value"])
		})
	case "opendatasoft":
		d.prose(obj(obj(m["metas"])["default"]), "metas.default.")
		fields := items(m["fields"])
		d.columns(len(fields), func(i int) string { s, _ := obj(fields[i])["name"].(string); return s }, func(i int, name string) {
			for _, k := range []string{"description", "description_ca", "description_es", "description_en", "description_fr"} {
				d.localized(fmt.Sprintf("fields[%d].%s", i, k), name, obj(fields[i])[k])
			}
		})
	case "socrata":
		res := obj(m["resource"])
		d.prose(res, "resource.")
		names, desc := items(res["columns_field_name"]), items(res["columns_description"])
		if len(desc) == 0 {
			return
		}
		if len(names) != len(desc) {
			r.DocumentationLimited = true
			return
		}
		d.columns(len(names), func(i int) string {
			s, _ := names[i].(string)
			// Socrata creates these columns and their descriptions for
			// polygon lookups. Keep the original indexes for other fields.
			if strings.HasPrefix(s, ":@computed_region_") {
				return ""
			}
			return s
		}, func(i int, name string) {
			d.add(fmt.Sprintf("resource.columns_description[%d]", i), name, desc[i])
		})
	case "dcat", "ogc_collections":
		d.prose(m, "")
	case "openapi":
		d.prose(obj(m["operation"]), "")
	}
}

// DatasetLink is a literal reference in a publisher field. No request,
// filter, credential or opaque query text is retained. A catalog link alone
// cannot establish the scope of any upstream subset.
type DatasetLink struct {
	Field string `json:"field"`
	Host  string `json:"host"`
	ID    string `json:"dataset_id"`
}

const generalitatHost = "analisi.transparenciacatalunya.cat"

var generalitatPath = regexp.MustCompile("^/(?:resource/([a-z0-9]{4}-[a-z0-9]{4})[.](?:csv|json|geojson|xml)|(?:d|[A-Za-z0-9_-]+/[A-Za-z0-9_-]+)/([a-z0-9]{4}-[a-z0-9]{4})(?:/about_data)?)/?$")

func (r *Row) readUpstream(m object) {
	seen := map[string]bool{}
	add := func(path, link string) {
		if reference(link) == "" {
			return
		}
		u, err := url.Parse(link)
		if err != nil || !strings.EqualFold(u.Host, generalitatHost) {
			return
		}
		parts := generalitatPath.FindStringSubmatch(u.EscapedPath())
		if parts == nil {
			return
		}
		id := parts[1] + parts[2]
		if seen[id] {
			return
		}
		if len(r.Upstream) >= 16 {
			r.DocumentationLimited = true
			return
		}
		seen[id] = true
		r.Upstream = append(r.Upstream, DatasetLink{Field: path, Host: generalitatHost, ID: id})
	}
	add("url", str(m["url"]))
	resources := items(m["resources"])
	if len(resources) > maxDocColumns {
		r.DocumentationLimited = true
		return
	}
	for i, raw := range resources {
		for _, field := range []string{"original_url", "url"} {
			add(fmt.Sprintf("resources[%d].%s", i, field), str(obj(raw)[field]))
		}
	}
}
