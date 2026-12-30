package resources

import (
	"path"
	"strings"
)

// Suggest a GeoJSON file only for a named Shapefile family in this exact
// dataset. The main file, attributes and index must all be listed. Keep
// edition prefixes intact. This is a discovery hint, never a download grant.
func spatialCandidates(listing, publisher *Dataset) map[string][]string {
	stems := map[string]map[string]bool{}
	for _, r := range listing.Resources {
		stem, ext := shapePart(r)
		if stem == "" {
			continue
		}
		if stems[stem] == nil {
			stems[stem] = map[string]bool{}
		}
		stems[stem][ext] = true
	}
	byStem := map[string][]string{}
	for _, r := range publisher.Resources {
		if r.Kind != "other" || strings.ContainsAny(r.Name, "/\\") {
			continue
		}
		name := strings.ToLower(r.Name)
		stem, ok := strings.CutSuffix(name, ".geojson")
		parts := stems[stem]
		if ok && parts[".shp"] && parts[".shx"] && parts[".dbf"] {
			byStem[stem] = append(byStem[stem], r.ID)
		}
	}
	return byStem
}

func shapePart(r Resource) (string, string) {
	if strings.ContainsAny(r.Name, "/\\") {
		return "", ""
	}
	name := strings.ToLower(r.Name)
	ext := path.Ext(name)
	switch ext {
	case ".shp", ".dbf", ".shx", ".prj":
		if r.Kind != "other" {
			return "", ""
		}
	case ".zip":
		if r.Kind != "zip" {
			return "", ""
		}
	default:
		return "", ""
	}
	return strings.TrimSuffix(name, ext), ext
}
