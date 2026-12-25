package sourcedir

import (
	"regexp"
	"strings"
	"unicode"
)

// CKAN organizations can be subject headings. Socrata attribution can be
// prose, a credit line, or a person. Accept only recognizable institutional
// labels in these indirect fields. Preserve the wording and the field path,
// since neither identifies an independent legal entity or a data producer.
var institution = regexp.MustCompile(`(?i)^(?:(?:` +
	`ajuntament|ayuntamiento|consell|consorci|consorcio|diputació|diputación|síndic|sindicatura|` +
	`departament|departamento|direcció|subdirecció|dirección|secretaria|agència|agencia|institut|instituto|` +
	`servei|servicio|escola|entitat|comissió|gabinet|oficina|patronat|corporació|centre|observatori|arxiu|` +
	`ferrocarrils|generalitat|gerència|biblioteca|universitat|ministerio|ministère|région|city of|county of|` +
	`ministry of|department of) .+|.+ (?:authority|council|agency|department|office|institute|university|` +
	`commission|municipality|bureau|observatory)|RENFE)$`)

func organizationType(m object) bool {
	if flag, ok := m["is_organization"]; ok && flag != true {
		return false
	}
	for _, k := range []string{"@type", "type"} {
		if t, ok := m[k]; ok {
			switch strings.ToLower(str(t)) {
			case "organization", "organisation", "org:organization", "foaf:organization",
				"https://schema.org/organization", "http://schema.org/organization", "http://xmlns.com/foaf/0.1/organization":
			default:
				return false
			}
		}
	}
	return true
}

// A publisher declaration may be a name or an organization object.
// Never select an arbitrary member of a multi-publisher declaration.
// The parser intentionally ignores owner accounts, author, creator,
// contact, emails and any unrecognized identifier or URI.
func organization(v any, path string, indirect bool) (string, string) {
	if list := items(v); list != nil {
		if len(list) != 1 {
			return "", ""
		}
		v, path = list[0], path+"[0]"
	}
	if m := obj(v); m != nil {
		if !organizationType(m) {
			return "", ""
		}
		for _, name := range []string{"name", "foaf:name", "title"} {
			if s := str(m[name]); s != "" {
				v, path = s, path+"."+name
				break
			}
		}
	}
	label := str(v)
	if label == "" || len(label) > 256 || strings.ContainsAny(label, "@<>|;:/\\") || strings.IndexFunc(label, unicode.IsLetter) < 0 {
		return "", ""
	}
	for _, r := range label {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) || r == unicode.ReplacementChar {
			return "", ""
		}
	}
	label = strings.Join(strings.Fields(label), " ")
	lower := strings.ToLower(label)
	switch lower {
	case "global", "none", "unknown", "null", "n.a.", "na", "unspecified", "anonymous", "admin", "other", "desconocido", "desconegut", "inconnu", "not available", "not specified", "no consta", "sense dades", "sin datos", "default":
		return "", ""
	}
	if strings.Contains(lower, " via ") || strings.Contains(lower, "a partir de") || strings.Contains(lower, "www.") || indirect && !institution.MatchString(label) {
		return "", ""
	}
	return label, path
}

func publisher(family string, m object) (string, string) {
	switch family {
	case "ckan":
		if v, ok := m["publisher"]; ok {
			return organization(v, "publisher", false)
		}
		if v, ok := m["publisher_name"]; ok {
			return organization(v, "publisher_name", false)
		}
		var declared []any
		for _, item := range items(m["extras"]) {
			e := obj(item)
			if str(e["key"]) == "publisher" {
				declared = append(declared, e["value"])
			}
		}
		if len(declared) == 1 {
			return organization(declared[0], "extras.publisher", false)
		}
		if len(declared) > 1 {
			return "", ""
		}
		o := obj(m["organization"])
		if !organizationType(o) {
			return "", ""
		}
		return organization(o["title"], "organization.title", true)
	case "socrata":
		r := obj(m["resource"])
		if v, ok := r["publisher"]; ok {
			return organization(v, "resource.publisher", false)
		}
		return organization(r["attribution"], "resource.attribution", true)
	case "opendatasoft":
		return organization(obj(obj(m["metas"])["default"])["publisher"], "metas.default.publisher", false)
	case "dcat", "ogc_collections":
		if v, ok := m["publisher"]; ok {
			return organization(v, "publisher", false)
		}
		return organization(m["dct:publisher"], "dct:publisher", false)
	}
	return "", ""
}
