package portals

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Seed describes one frozen portal/dataset pair. Options are ordered probes,
// not independent datasets. Metadata is the private input for the adapter,
// not an HTTP receipt. For CKAN it is an envelope around the package from
// package_search. Socrata column arrays are adapted to the view reader.
// MetadataSource identifies the actual bulk response.
type Seed struct {
	Portal         string          `json:"portal"`
	DatasetID      string          `json:"dataset_id"`
	Title          string          `json:"title"`
	URL            string          `json:"url"`
	Route          string          `json:"route"`
	Options        []Request       `json:"options"`
	Metadata       json.RawMessage `json:"-"`
	MetadataSource Source          `json:"metadata_source"`
}

func seedRead(file string, v any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("invalid catalogue file %s: %w", filepath.Base(file), err)
	}
	return nil
}

func seedBytes(file string, source Source) ([]byte, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if _, err := time.Parse(time.DateOnly, source.AccessDate); err != nil || source.ResolvedURL != "" || source.Extract != nil || source.SHA256 != snapshot.Hash(b) || source.Bytes != 0 && source.Bytes != len(b) {
		return nil, fail("digest_mismatch", "invalid catalogue receipt for "+filepath.Base(file))
	}
	return b, nil
}

// LoadSeeds preserves order and membership within each saved catalogue. The newer
// Socrata census replaces the older Socrata slice in its entirety.
func LoadSeeds(portalAuditDir, portalMetadataDir string) ([]Seed, error) {
	var catalog []Seed
	if err := seedRead(filepath.Join(portalAuditDir, "catalog.json"), &catalog); err != nil {
		return nil, err
	}
	seeds, err := sodaSeeds(portalMetadataDir)
	if err != nil {
		return nil, err
	}
	for _, d := range catalog {
		if d.Portal == "generalitat" || d.Portal == "idescat" || d.Route == "metadata" {
			continue
		}
		if d.Portal != "diba" && ckanSites[d.Portal] == "" || !ckanUUID.MatchString(d.DatasetID) || strings.TrimSpace(d.Title) == "" || !permitted(d.Portal, d.URL) || d.Route == "" {
			return nil, fail("invalid_request", "invalid portal catalogue entry")
		}
		seeds = append(seeds, Seed{Portal: d.Portal, DatasetID: d.DatasetID, Title: d.Title, URL: d.URL, Route: d.Route})
	}
	index, err := seedIndex(seeds)
	if err != nil {
		return nil, err
	}
	if err := dibaSeeds(portalAuditDir, index); err != nil {
		return nil, err
	}
	if err := ckanSeeds(filepath.Join(portalAuditDir, "ckan"), index); err != nil {
		return nil, err
	}
	for _, s := range seeds {
		if len(s.Options) == 0 {
			return nil, fail("schema_changed", "missing route for "+s.Portal+"/"+s.DatasetID)
		}
	}
	return seeds, nil
}

func seedIndex(seeds []Seed) (map[[2]string]*Seed, error) {
	index := make(map[[2]string]*Seed, len(seeds))
	for i := range seeds {
		s := &seeds[i]
		key := [2]string{s.Portal, s.DatasetID}
		if index[key] != nil || s.Portal == "" || s.DatasetID == "" {
			return nil, fail("invalid_request", "missing or duplicate portal catalogue identity")
		}
		index[key] = s
	}
	return index, nil
}

func sodaSeeds(dir string) ([]Seed, error) {
	var sources []struct {
		Source
		File           string
		Entries, Total int
	}
	if err := seedRead(filepath.Join(dir, "sources.json"), &sources); err != nil {
		return nil, err
	}
	var seeds []Seed
	for i, s := range sources {
		if s.File != fmt.Sprintf("raw/page-%d.json", i) || s.Entries < 1 || s.Entries > 500 || s.Total != sources[0].Total || s.URL != fmt.Sprintf("%s/api/catalog/v1?domains=%s&only=datasets&limit=500&offset=%d&order=dataset_id", sodaBase, socrataHost, len(seeds)) {
			return nil, fail("invalid_request", "invalid Socrata catalogue page")
		}
		b, err := seedBytes(filepath.Join(dir, s.File), s.Source)
		if err != nil {
			return nil, err
		}
		page, err := sodaSearch(context.Background(), Request{Limit: 500, Offset: len(seeds)}, func(context.Context, string) ([]byte, error) { return b, nil })
		if err != nil {
			return nil, err
		}
		if *page.Total != s.Total || len(page.Datasets) != s.Entries {
			return nil, fail("schema_changed", "inconsistent Socrata page counts")
		}
		s.Bytes = len(b)
		var schema struct {
			Results []struct {
				Resource struct {
					ID     string
					Keys   []string `json:"columns_field_name"`
					Types  []string `json:"columns_datatype"`
					Labels []string `json:"columns_name"`
				}
			}
		}
		if err := json.Unmarshal(b, &schema); err != nil || len(schema.Results) != len(page.Datasets) {
			return nil, fail("schema_changed", "invalid Socrata catalogue schema")
		}
		for j, d := range page.Datasets {
			r := schema.Results[j].Resource
			if r.ID != d.ID || len(r.Keys) == 0 || len(r.Types) != len(r.Keys) || len(r.Labels) != len(r.Keys) {
				return nil, fail("schema_changed", "inconsistent Socrata field metadata")
			}
			// Adapt the three aligned publisher arrays to the view reader without
			// replacing original type labels or inferring unreported licenses.
			type column struct{ FieldName, DataTypeName, Name string }
			cols := make([]column, len(r.Keys))
			seen := make(map[string]bool, len(r.Keys))
			for k, key := range r.Keys {
				if key == "" || seen[key] {
					return nil, fail("schema_changed", "blank or repeated Socrata column")
				}
				seen[key] = true
				cols[k] = column{key, r.Types[k], r.Labels[k]}
			}
			view, err := json.Marshal(map[string]any{"assetType": "dataset", "id": d.ID, "name": d.Title, "columns": cols, "attribution": d.Publisher, "license": map[string]string{"name": d.License}})
			if err != nil {
				return nil, err
			}
			q := Request{Portal: "generalitat", DatasetID: d.ID, Limit: 5}
			seeds = append(seeds, Seed{Portal: q.Portal, DatasetID: d.ID, Title: d.Title, URL: d.URL, Route: "socrata", Options: []Request{q}, Metadata: view, MetadataSource: s.Source})
		}
	}
	if len(seeds) == 0 || len(seeds) != sources[0].Total {
		return nil, fail("schema_changed", "incomplete Socrata catalogue")
	}
	return seeds, nil
}

func dibaSeeds(root string, index map[[2]string]*Seed) error {
	dir := filepath.Join(root, "diba", "store", pages)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !snapshot.DigestPattern.MatchString(id) || entry.Name() != id+".json" {
			continue
		}
		if _, err := Replay(context.Background(), filepath.Dir(dir), Lookup{ID: id}); err != nil {
			return err
		}
		var page capture
		if err := seedRead(filepath.Join(dir, entry.Name()), &page); err != nil {
			return err
		}
		if page.Request.Portal != "diba" || len(page.Inputs) == 0 || page.Inputs[0].URL != dibaCatalog {
			continue
		}
		src := page.Inputs[0]
		var catalog struct{ Dataset []dibaPackage }
		if err := dibaDecode(src.Data, &catalog); err != nil {
			return err
		}
		for _, p := range catalog.Dataset {
			s := index[[2]string{"diba", p.Identifier}]
			if s == nil {
				continue
			}
			if s.URL != dibaCatalog {
				return fail("invalid_request", "incorrect DIBA catalogue URL")
			}
			_, resources := p.describe()
			slices.SortStableFunc(resources, func(a, b dibaSource) int {
				if a.Mode == b.Mode {
					return 0
				}
				if a.Mode == s.Route {
					return -1
				}
				if b.Mode == s.Route {
					return 1
				}
				return 0
			})
			for _, r := range resources {
				s.Options = append(s.Options, Request{Portal: s.Portal, DatasetID: s.DatasetID, ResourceID: r.ID, Limit: 5})
			}
			s.Metadata, s.MetadataSource = src.Data, src.Source
		}
		return nil
	}
	return fail("invalid_request", "missing DIBA catalogue capture")
}

func ckanSeeds(dir string, index map[[2]string]*Seed) error {
	var sources map[string]Source
	if err := seedRead(filepath.Join(dir, "sources.json"), &sources); err != nil {
		return err
	}
	for _, portal := range []string{"aoc", "barcelona", "girona", "reus"} {
		src := sources[portal]
		b, err := seedBytes(filepath.Join(dir, portal+".json"), src)
		if err != nil {
			return err
		}
		seeds, err := ckanDiscovery(portal, src, b, index)
		if err != nil {
			return err
		}
		for _, s := range seeds {
			*index[[2]string{portal, s.DatasetID}] = s
		}
	}
	return nil
}

func ckanDiscovery(portal string, src Source, b []byte, index map[[2]string]*Seed) ([]Seed, error) {
	if ckanSites[portal] == "" || src.URL != ckanSites[portal]+"/api/3/action/package_search?rows=1000&sort=name%20asc" {
		return nil, fail("invalid_request", "unexpected CKAN catalogue source")
	}
	src.Bytes = len(b)
	var catalog struct {
		Count   *int
		Results []json.RawMessage
	}
	if err := ckanRead(context.Background(), func(context.Context, string) ([]byte, error) { return b, nil }, src.URL, &catalog); err != nil {
		return nil, fmt.Errorf("%s: %w", portal, err)
	}
	if catalog.Count == nil || catalog.Results == nil || len(catalog.Results) != *catalog.Count {
		return nil, fail("schema_changed", "incomplete CKAN catalogue")
	}
	var out []Seed
	seen := map[string]bool{}
	for _, raw := range catalog.Results {
		var pkg ckanPackage
		if err := json.Unmarshal(raw, &pkg); err != nil {
			return nil, err
		}
		if seen[pkg.ID] {
			return nil, fail("schema_changed", "duplicate CKAN package")
		}
		seen[pkg.ID] = true
		old := index[[2]string{portal, pkg.ID}]
		if index != nil && old == nil {
			continue
		}
		d, err := pkg.dataset(portal)
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", portal, pkg.ID, err)
		}
		s := Seed{Portal: portal, DatasetID: d.ID, Title: d.Title, URL: d.URL, Route: "metadata"}
		if old != nil {
			if old.URL != d.URL {
				return nil, fail("schema_changed", "CKAN package URL differs from the saved identity")
			}
			s = *old
		}
		s.Options, err = seedOptions(portal, d, raw)
		if err != nil {
			return nil, err
		}
		if old == nil && len(s.Options) > 0 {
			s.Route = "ckan"
		}
		s.Metadata = append(append([]byte(`{"success":true,"result":`), raw...), '}')
		s.MetadataSource = src
		out = append(out, s)
	}
	return out, nil
}

// Prefer bounded DataStore probes, then small in-budget files. Use the
// publisher's modification or creation time as an edition hint, with
// catalogue order as a stable tiebreaker. File size may be text or numeric.
func seedOptions(portal string, d Dataset, raw []byte) ([]Request, error) {
	var extra struct {
		Resources []struct {
			Created  string
			Modified string `json:"last_modified"`
			Size     json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &extra); err != nil || len(extra.Resources) != len(d.Resources) {
		return nil, fail("schema_changed", "inconsistent CKAN package resources")
	}
	type option struct {
		id, date string
		priority int
		size     int64
	}
	var options []option
	for i, r := range d.Resources {
		if r.Mode == "metadata" {
			continue
		}
		info := extra.Resources[i]
		size, _ := strconv.ParseInt(strings.Trim(string(info.Size), `"`), 10, 64)
		rank := 1
		switch {
		case r.Mode == "ckan_datastore" || r.Mode == "gtfs_rt_pb":
			rank, size = 0, 0
		case size <= 0:
			rank, size = 2, 0
		case size > maxResponse:
			rank = 3
		}
		options = append(options, option{r.ID, cmp.Or(info.Modified, info.Created), rank, size})
	}
	slices.SortStableFunc(options, func(a, b option) int {
		return cmp.Or(cmp.Compare(a.priority, b.priority), cmp.Compare(a.size, b.size), cmp.Compare(b.date, a.date))
	})
	var requests []Request
	for _, o := range options {
		requests = append(requests, Request{Portal: portal, DatasetID: d.ID, ResourceID: o.id, Limit: 5})
	}
	return requests, nil
}
