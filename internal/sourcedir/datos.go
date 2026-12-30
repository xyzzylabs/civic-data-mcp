package sourcedir

import (
	"regexp"
	"strings"
)

// The regional study uses one row per dcat:Dataset, not one row per
// distribution. Counts, ASK results and generic SPARQL are not directories.
// https://datos.gob.es/en/ejemplos-sparql (accessed 2026-12-30).
const datosDatasetPrefix = "https://datos.gob.es/catalogo/"

var datosSlug = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,511}$`)
var datosAuthority = regexp.MustCompile(`^https?://datos\.gob\.es/recurso/sector-publico/org/Organismo/[A-Z0-9]{6,12}$`)

func isDatosIndex(host, path string) bool {
	return strings.EqualFold(host, "datos.gob.es") && strings.TrimSuffix(path, "/") == "/virtuoso/sparql"
}

func datosDatasetBindings(root object) ([]any, bool) {
	vars := map[string]bool{}
	for _, raw := range items(obj(root["head"])["vars"]) {
		k := str(raw)
		if vars[k] {
			return nil, false
		}
		switch k {
		case "dataset", "publisher", "title", "identifier", "modified", "areas":
			vars[k] = true
		default:
			return nil, false
		}
	}
	rows := items(obj(root["results"])["bindings"])
	if !vars["dataset"] || !vars["publisher"] || !vars["title"] || len(rows) == 0 || len(rows) > maxEntries {
		return nil, false
	}
	for _, raw := range rows {
		row := obj(raw)
		ds, pub := obj(row["dataset"]), obj(row["publisher"])
		link, ok := strings.CutPrefix(str(ds["value"]), datosDatasetPrefix)
		if !ok || !datosSlug.MatchString(link) || reference(str(ds["value"])) == "" ||
			str(obj(row["title"])["value"]) == "" ||
			str(ds["type"]) != "uri" || str(pub["type"]) != "uri" || !datosAuthority.MatchString(str(pub["value"])) {
			return nil, false
		}
		// In this projection the publisher code is also the dataset slug prefix.
		_, publisherCode, found := strings.Cut(str(pub["value"]), "/Organismo/")
		code, name, hasSlug := strings.Cut(link, "-")
		if !found || !hasSlug || name == "" || !strings.EqualFold(code, publisherCode) {
			return nil, false
		}
		for k, binding := range row {
			node := obj(binding)
			kind := str(node["type"])
			_, text := node["value"].(string)
			if !vars[k] || !text || (kind != "literal" && kind != "typed-literal" && kind != "uri") ||
				(k == "title" && kind == "uri") {
				return nil, false
			}
		}
	}
	return rows, true
}
