package acquire

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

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

func (a Engine) selectCity(slug string) (packs.Pack, bool) {
	if slug == a.Pack.City {
		return a.Pack, true
	}
	for _, p := range a.Other {
		if p.City == slug {
			return p, true
		}
	}
	return packs.Pack{}, false
}

// Cities describes the enabled acquisition list. Installed counts come from
// local manifests. Individual queries and cache hits verify the source bytes.
func (a Engine) Cities(root string, _ CitiesRequest) (CitiesResult, error) {
	local, err := snapshot.List(root)
	if err != nil {
		return CitiesResult{}, err
	}
	result := CitiesResult{Default: a.Pack.City}
	for _, pack := range append([]packs.Pack{a.Pack}, a.Other...) {
		c := City{City: pack.City, Name: pack.Name, Code: pack.Code, Timezone: pack.Timezone, Sources: len(pack.Sources)}
		if c.Name == "" {
			c.Name = c.City
		}
		datasets := map[string]bool{}
		for _, s := range pack.Sources {
			datasets[s.DatasetID] = true
			for _, v := range versions(local, s) {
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
