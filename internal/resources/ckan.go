package resources

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Federated imports a bounded CKAN package_search result and one distribution
// projection. Derive both keys independently. Never match a translated title.
func Federated(ctx context.Context, root, base, day, ckan, sparql string) (string, error) {
	if !address(base) || strings.HasSuffix(base, "/") || strings.ContainsAny(base, "?#") || !date(day) {
		return "", invalid("expected CKAN base URL and common observation date")
	}
	c, err := read(ckan, 32<<20)
	if err != nil {
		return "", err
	}
	s, err := read(sparql, 32<<20)
	if err != nil {
		return "", err
	}
	idx, err := crosswalk(base, day, c, s)
	if err != nil {
		return "", err
	}
	v := inventory{index: idx}
	if err := v.verify(ctx, ""); err != nil {
		return "", err
	}
	return v.save(root)
}

func format(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "csv", "text/csv":
		return "csv"
	case "pdf", "application/pdf":
		return "pdf"
	case "zip", "application/zip":
		return "zip"
	}
	return "other"
}
func crosswalk(base, day string, c, s []byte) (Index, error) {
	var city struct {
		Success bool
		Result  struct {
			Count   *int
			Results []struct {
				ID, Name, Title string
				Resources       []struct{ ID, URL, Format, Name string }
			}
		}
	}
	var fed struct {
		Results struct {
			Bindings []map[string]struct{ Type, Value string }
		}
	}
	if !jsoncheck.UniqueJSON(c) || !jsoncheck.UniqueJSON(s) || json.Unmarshal(c, &city) != nil || !city.Success || city.Result.Count == nil || *city.Result.Count != len(city.Result.Results) || len(city.Result.Results) < 1 || json.Unmarshal(s, &fed) != nil || len(fed.Results.Bindings) == 0 {
		return Index{}, invalid("expected a complete CKAN page and SPARQL distribution bindings")
	}
	pub := Catalog{ID: "ckan", Role: "publisher", AccessDate: day, DocumentSHA: snapshot.Hash(c)}
	listed := Catalog{ID: "federation", Role: "national", AccessDate: day, DocumentSHA: snapshot.Hash(s)}
	prefix := base + "/dataset/"
	for _, p := range city.Result.Results {
		if !token.MatchString(p.Name) || p.Resources == nil {
			return Index{}, invalid("missing package slug or resources")
		}
		d := Dataset{ID: p.ID, Identifier: prefix + p.Name, Title: strings.TrimSpace(p.Title), Resources: []Resource{}}
		for _, r := range p.Resources {
			if r.URL != prefix+p.ID+"/resource/"+r.ID+"/download" {
				return Index{}, invalid("CKAN resource URL inconsistent with package and resource IDs")
			}
			d.Resources = append(d.Resources, Resource{ID: r.ID, URL: r.URL, Name: strings.TrimSpace(r.Name), Kind: format(r.Format)})
		}
		pub.Datasets = append(pub.Datasets, d)
	}
	positions := map[string]int{}
	for _, row := range fed.Results.Bindings {
		uri, identifier, link := row["dataset"].Value, row["identifier"].Value, row["link"].Value
		tail, ok := strings.CutPrefix(link, prefix)
		path := strings.Split(tail, "/")
		if !ok || len(path) != 4 || path[1] != "resource" || path[3] != "download" || !address(uri) || row["dataset"].Type != "uri" || !strings.HasPrefix(identifier, prefix) || !token.MatchString(strings.TrimPrefix(identifier, prefix)) {
			return Index{}, invalid("invalid federated distribution reference")
		}
		id, rid := path[0], path[2]
		pos, exists := positions[uri]
		if !exists {
			pos = len(listed.Datasets)
			positions[uri] = pos
			listed.Datasets = append(listed.Datasets, Dataset{ID: id, Identifier: identifier, Title: strings.TrimSpace(row["title"].Value)})
		}
		d := &listed.Datasets[pos]
		if d.ID != id || d.Identifier != identifier || d.Title != strings.TrimSpace(row["title"].Value) {
			return Index{}, invalid("ambiguous distribution group")
		}
		d.Resources = append(d.Resources, Resource{ID: rid, URL: link, Name: strings.TrimSpace(row["name"].Value), Kind: format(row["format"].Value)})
	}
	return Index{Schema: "resource-index/v1", Catalogs: []Catalog{pub, listed}}, nil
}
