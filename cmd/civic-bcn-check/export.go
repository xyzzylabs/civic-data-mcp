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

// Export positive second-pass samples only, never acquisition grants or
// network instructions. Bind the projected catalog to the offline report.
func (s *session) exportSamples(out report, raw []byte, dir string) error {
	var c catalog
	if s.client != nil || json.Unmarshal(raw, &c) != nil || digest(raw) != out.Catalog {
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
	reportBytes, err := json.Marshal(out)
	if err != nil {
		return err
	}
	cat := resources.Catalog{ID: "spatial-samples", Role: "publisher", DocumentSHA: digest(append(reportBytes, '\n'))}
	budget := 32 << 20
	for _, row := range out.Rows {
		if len(row.Attempts) == 0 {
			continue
		}
		a := row.Attempts[len(row.Attempts)-1]
		if a.Observed == 0 || a.ID != row.Selected || (a.Via != "geoportal" && a.Via != "stream" && a.Via != "pages") {
			continue
		}
		rec := a.Receipts[len(a.Receipts)-1]
		at, err := time.Parse(time.RFC3339Nano, rec.At)
		if err != nil {
			return invalid
		}
		day := at.UTC().Format(time.DateOnly)
		cat.AccessDate = max(cat.AccessDate, day)
		var b []byte
		name := row.Slug
		if a.Via == "geoportal" {
			b, err = bounded(filepath.Join(s.dir, "geo-"+digest([]byte(rec.URL))+".bin"), 2<<20)
			if err != nil || digest(b) != rec.SHA {
				return invalid
			}
			if a.Service.Layer != "" {
				name = a.Service.Layer
			}
		} else {
			key := "package-"
			if a.Via == "pages" {
				key = "file-"
			}
			f, err := os.Open(filepath.Join(s.dir, key+a.ID+".bin"))
			if err != nil {
				return err
			}
			b, err = fileprobe.CapturePages(f, sizes[a.ID])
			ok := verifyBytes(f, int64(rec.Bytes), rec.SHA)
			f.Close()
			if err != nil || !ok {
				return invalid
			}
		}
		budget -= len(b)
		if budget < 0 || len(cat.Datasets) >= 128 {
			return fmt.Errorf("sample index limit exceeded")
		}
		sha := digest(b)
		if err = save(filepath.Join(dir, sha), b); err != nil {
			return err
		}
		r := resources.Resource{ID: a.ID, Name: name, URL: rec.URL, Kind: a.Format, Capture: &resources.Capture{SHA: sha, AccessDate: day, Scope: "sample"}}
		cat.Datasets = append(cat.Datasets, resources.Dataset{ID: row.ID, Identifier: base + "/dataset/" + row.Slug, Title: row.Slug, Resources: []resources.Resource{r}})
	}
	if len(cat.Datasets) == 0 {
		return fmt.Errorf("no verified spatial samples")
	}
	data, err := json.Marshal(resources.Index{Schema: "resource-index/v1", Catalogs: []resources.Catalog{cat}})
	if err != nil {
		return err
	}
	return save(filepath.Join(dir, "manifest.json"), append(data, '\n'))
}
