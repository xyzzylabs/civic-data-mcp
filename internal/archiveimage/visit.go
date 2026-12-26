package archiveimage

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// VisitDescriptions emits saved Commons search and detail metadata without
// opening any image payload. Exact IIIF manifests already flow through
// archives.VisitDescriptions. A Commons date statement can describe a digitized
// copy or a transfer. The timeline may extract mentions from captions or titles,
// but must never promote these timestamps to published or event dates.
func VisitDescriptions(ctx context.Context, root string, visit func(archives.Archive, archives.Receipt, archives.Item) error) error {
	a := archives.Archive{ID: "commons", Name: "Wikimedia Commons", Endpoint: commons + "/w/api.php", Protocol: "MediaWiki Action API"}
	return visitEntries(ctx, root, func(id string, x entry) error {
		if x.Search == nil || x.Search.Archive != "commons" {
			return nil
		}
		p, err := parsePage(*x.Search, x.Data, id, x.Access)
		if err != nil {
			return err
		}
		c := archives.Receipt{Archive: a.ID, CaptureID: id, URL: p.MetadataURL, AccessDate: p.AccessDate, SHA256: p.SHA, Bytes: len(x.Data), Kind: "records", Items: len(p.Rows), More: p.Next > 0}
		for _, r := range p.Rows {
			item := archives.Item{Archive: a.ID, CaptureID: id, ID: r.Identifier, Link: r.RecordURL, Titles: []string{r.Title}, Rights: r.Rights}
			if r.Description != "" {
				item.Subjects = []string{r.Description}
			}
			if r.Author != "" {
				item.Creators = []string{r.Author}
			}
			if err := visit(a, c, item); err != nil {
				return err
			}
		}
		return nil
	})
}

func visitEntries(ctx context.Context, root string, visit func(string, entry) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Join(root, folder)
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	problem := fail("store_error", "cannot enumerate saved archive image descriptions")
	if err != nil || !st.IsDir() {
		return problem
	}
	f, err := os.Open(dir)
	if err != nil {
		return problem
	}
	defer f.Close()
	if inside, err := f.Stat(); err != nil || !os.SameFile(st, inside) {
		return problem
	}
	entries, err := f.ReadDir(513)
	if err != nil && err != io.EOF {
		return problem
	}
	tooBig := fail("budget_exceeded", "saved image descriptions exceed 512 directory entries or 48 MiB")
	if len(entries) > 512 {
		return tooBig
	}
	var ids []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".pending-") {
			continue
		}
		if id, ok := strings.CutSuffix(name, ".jpg"); ok && snapshot.DigestPattern.MatchString(id) {
			continue
		}
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !snapshot.DigestPattern.MatchString(id) {
			return problem
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	remaining := 48 << 20
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := loadFile(root, folder, id+".json", maxMetadata, id)
		if err != nil {
			return err
		}
		remaining -= len(b)
		if remaining < 0 {
			return tooBig
		}
		x, err := decodeEntry(b)
		if err != nil {
			return err
		}
		if err := visit(id, x); err != nil {
			return err
		}
	}
	return ctx.Err()
}
