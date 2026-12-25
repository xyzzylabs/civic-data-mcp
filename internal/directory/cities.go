// Package directory exposes reviewed releases and installed edition counts.
// It never acquires sources and has no built-in selection of cities.
package directory

import (
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/regions"
)

type Directory struct {
	packs []regions.Pack
}

// New uses the operator's ordered list of validated, immutable packs.
func New(lib []regions.Pack) Directory { return Directory{packs: lib} }

type CitiesRequest struct{}
type CitiesResult struct {
	Default string `json:"default_city"`
	Cities  []City `json:"cities"`
}
type City struct {
	City      string `json:"city"`
	Name      string `json:"name"`
	Code      string `json:"municipality_code,omitempty"`
	Timezone  string `json:"timezone"`
	Datasets  int    `json:"datasets"`
	Sources   int    `json:"sources"`
	Installed int    `json:"pinned_sources_installed"`
}

func (d Directory) selectCity(name string) (regions.Pack, bool) {
	for _, p := range d.packs {
		if p.City == name {
			return p, true
		}
	}
	slug := catalog.CityKey(name)
	if slug == "" {
		return regions.Pack{}, false
	}
	var selected regions.Pack
	for _, p := range d.packs {
		if p.City != slug && catalog.CityKey(p.Name) != slug && !slices.ContainsFunc(p.CityAliases, func(alias string) bool { return catalog.CityKey(alias) == slug }) {
			continue
		}
		// Never pick a city based on pack order when display names coincide.
		if selected.City != "" {
			return regions.Pack{}, false
		}
		selected = p
	}
	return selected, selected.City != ""
}

// Cities describes configured cities. Counts come from local manifests.
// Individual queries and cache hits verify the source bytes.
func (d Directory) Cities(root string, _ CitiesRequest) (CitiesResult, error) {
	if len(d.packs) == 0 {
		return CitiesResult{Cities: []City{}}, nil
	}
	local, err := snapshot.List(root)
	if err != nil {
		return CitiesResult{}, err
	}
	result := CitiesResult{Default: d.packs[0].City}
	for _, pack := range d.packs {
		c := City{City: pack.City, Name: pack.Name, Code: pack.Code, Timezone: pack.Timezone, Sources: len(pack.Sources)}
		if c.Name == "" {
			c.Name = c.City
		}
		datasets := map[string]bool{}
		for _, s := range pack.Sources {
			datasets[s.DatasetID] = true
			for _, v := range Versions(local, s) {
				if v.Source.Input.SHA256 == s.Input.SHA256 {
					c.Installed++
					break
				}
			}
		}
		c.Datasets = len(datasets)
		result.Cities = append(result.Cities, c)
	}
	return result, nil
}
