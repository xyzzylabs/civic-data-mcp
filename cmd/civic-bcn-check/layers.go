package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
	"github.com/xyzzylabs/civic-data-mcp/internal/resources"
)

// Export an explicit selection of rows for local reading. This never changes
// an old availability capture into a readable layer in place.
func (s *session) exportLayers(out report, raw []byte, dir string, limit int) error {
	var c catalog
	if s.client != nil || digest(raw) != out.Catalog || json.Unmarshal(raw, &c) != nil || limit < 1 || limit > 256 {
		return invalid
	}
	sizes := map[string]int64{}
	for _, d := range c.Result.Results {
		for _, r := range d.Resources {
			sizes[r.ID] = size(r)
		}
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	b, e := json.Marshal(out)
	if e != nil {
		return e
	}
	cat := resources.Catalog{ID: "geopackage-layers", Role: "publisher", DocumentSHA: digest(append(b, '\n'))}
	budget := 32 << 20
	for _, row := range out.Rows {
		if len(row.Attempts) == 0 {
			continue
		}
		a := row.Attempts[len(row.Attempts)-1]
		if a.ID != row.Selected || a.Format != "gpkg" || a.Observed == 0 || len(a.Receipts) == 0 {
			continue
		}
		rec := a.Receipts[len(a.Receipts)-1]
		at, err := time.Parse(time.RFC3339Nano, rec.At)
		if err != nil {
			return invalid
		}
		day := at.UTC().Format(time.DateOnly)
		key := "file-" + a.ID
		switch {
		case a.Via == "stream":
			key = "package-" + a.ID
		case len(a.Receipts) > 1 && a.Receipts[len(a.Receipts)-2].Alias != "":
			key += "-static"
		case len(a.Receipts) > 1:
			key = "small-" + a.ID
		}
		path := filepath.Join(s.dir, key+".bin")
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != int64(rec.Bytes) {
			return invalid
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		pages, layer, err := fileprobe.CaptureLayer(f, sizes[a.ID], info.Size(), rec.SHA, "", a.Reason == "geopackage_tile", limit)
		verified := verifyBytes(f, info.Size(), rec.SHA)
		f.Close()
		if !verified {
			return invalid
		}
		if err != nil {
			return fmt.Errorf("cannot extract layer for resource %s: %w", a.ID, err)
		}
		budget -= len(pages)
		if budget < 0 || len(cat.Datasets) >= 128 {
			return fmt.Errorf("layer index limit exceeded, lower -layer-limit")
		}
		sha := digest(pages)
		if err = save(filepath.Join(dir, sha), pages); err != nil {
			return err
		}
		r := resources.Resource{ID: a.ID, Name: layer.Layer, URL: rec.URL, Kind: "gpkg_layer", Capture: &resources.Capture{SHA: sha, AccessDate: day, Scope: "sample"}}
		cat.AccessDate = max(cat.AccessDate, day)
		cat.Datasets = append(cat.Datasets, resources.Dataset{ID: row.ID, Identifier: base + "/dataset/" + row.Slug, Title: row.Slug, Resources: []resources.Resource{r}})
	}
	if len(cat.Datasets) == 0 {
		return fmt.Errorf("no GeoPackage layer selected")
	}
	data, err := json.Marshal(resources.Index{Schema: "resource-index/v1", Catalogs: []resources.Catalog{cat}})
	if err != nil {
		return err
	}
	return save(filepath.Join(dir, "manifest.json"), append(data, '\n'))
}
