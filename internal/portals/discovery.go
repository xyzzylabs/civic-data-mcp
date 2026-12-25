package portals

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// DiscoveryURL is the only allowed bulk endpoint for this provider and page.
func DiscoveryURL(portal string, offset int) string {
	switch portal {
	case "fgc", "occitanie", "sncf":
		return ODSCatalogURL(portal, offset)
	case "cnmc", "renfe", "valencia":
		if offset == 0 {
			return ckanSites[portal] + "/api/3/action/package_search?rows=1000&sort=name%20asc"
		}
	}
	return ""
}

// DiscoveryPage verifies source identity and bytes, then derives bounded query
// candidates. A candidate is not evidence that the publisher returned rows.
func DiscoveryPage(portal string, offset int, src Source, b []byte) ([]Seed, int, error) {
	if _, err := time.Parse(time.DateOnly, src.AccessDate); err != nil || len(b) > maxResponse || src.Bytes != len(b) || src.SHA256 != snapshot.Hash(b) || src.URL == "" || src.URL != DiscoveryURL(portal, offset) || src.ResolvedURL != "" || src.Extract != nil {
		return nil, 0, fmt.Errorf("invalid discovery receipt for %s", portal)
	}
	if odsHosts[portal] != "" {
		items, total, err := odsCatalogItems(portal, offset, b)
		if err != nil {
			return nil, 0, err
		}
		var seeds []Seed
		for _, item := range items {
			d := item.dataset
			s := Seed{Portal: portal, DatasetID: d.ID, Title: d.Title, URL: d.URL, Route: "metadata", MetadataSource: src, Metadata: item.raw}
			if d.Resources[0].Mode == "ods_records" {
				s.Route = "ods_records"
				s.Options = odsOptions(portal, d)
			}
			seeds = append(seeds, s)
		}
		return seeds, total, nil
	}
	seeds, err := ckanDiscovery(portal, src, b, nil)
	return seeds, len(seeds), err
}

// Discovery stores the complete ordered list of receipts for one portal.
// Page filenames are generated locally, never taken from an upstream response.
type Discovery struct {
	Portal  string   `json:"portal"`
	Sources []Source `json:"sources"`
}

func (d Discovery) File(offset int) string { return fmt.Sprintf("%s-%d.json", d.Portal, offset) }

// LoadDiscovery fails closed on omitted, duplicate, reordered or altered pages.
func LoadDiscovery(dir, portal string) ([]Seed, error) {
	if DiscoveryURL(portal, 0) == "" {
		return nil, fmt.Errorf("unknown bulk portal %q", portal)
	}
	raw, err := os.ReadFile(filepath.Join(dir, portal+"-sources.json"))
	if err != nil {
		return nil, err
	}
	var d Discovery
	if json.Unmarshal(raw, &d) != nil || d.Portal != portal || len(d.Sources) == 0 || len(d.Sources) > 100 {
		return nil, fmt.Errorf("invalid discovery manifest")
	}
	var out []Seed
	total := -1
	seen := map[string]bool{}
	for _, src := range d.Sources {
		if len(out) == total {
			return nil, fmt.Errorf("unexpected extra page")
		}
		b, err := os.ReadFile(filepath.Join(dir, d.File(len(out))))
		if err != nil {
			return nil, err
		}
		batch, n, err := DiscoveryPage(portal, len(out), src, b)
		if err != nil {
			return nil, err
		}
		if total >= 0 && n != total || n > 0 && len(batch) == 0 {
			return nil, fmt.Errorf("discovery count changed or missing page")
		}
		total = n
		for _, s := range batch {
			if seen[s.DatasetID] {
				return nil, fmt.Errorf("duplicate dataset %q", s.DatasetID)
			}
			seen[s.DatasetID] = true
			out = append(out, s)
		}
	}
	if total != len(out) {
		return nil, fmt.Errorf("incomplete discovery for %s", portal)
	}
	return out, nil
}

// CuratedSeeds uses the same fixed series as the live search and query paths.
func CuratedSeeds(portal string) []Seed {
	ds := NationalDatasets(portal)
	if portal == "miteco" {
		ds = []Dataset{FuelDataset()}
	}
	if portal == "sepe" {
		ds = sepeDatasets()
	}
	var seeds []Seed
	for _, d := range ds {
		seeds = append(seeds, Seed{Portal: portal, DatasetID: d.ID, Title: d.Title, URL: d.URL, Route: "curated", Options: []Request{{Portal: portal, DatasetID: d.ID, Limit: 5}}})
	}
	return seeds
}
