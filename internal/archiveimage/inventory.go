package archiveimage

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/archives"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Discover uses the same bounded metadata-only operation as search_archive_images.
func Discover(ctx context.Context, root string, q Search) (Page, error) {
	return search(ctx, root, q)
}

// Read replays the pinned description and verifies any attached image.
func Read(ctx context.Context, root, id string) (Page, error) { return read(ctx, root, id) }

// VerifiedBytes rechecks the digest at the point of export. The relative
// path can only describe the JPEG bound to a previously verified Image.
func VerifiedBytes(root string, img Image) ([]byte, error) {
	if !snapshot.DigestPattern.MatchString(img.SHA) || img.Path != filepath.Join(folder, img.SHA+".jpg") || img.Bytes < 1 || img.Bytes > imageLimit {
		return nil, invalid("expected a verified archive image")
	}
	b, err := loadFile(root, folder, img.SHA+".jpg", imageLimit, img.SHA)
	if err != nil {
		return nil, err
	}
	if len(b) != img.Bytes {
		return nil, fail("digest_mismatch", "archive image length changed")
	}
	return b, nil
}

// Inventory verifies saved search pages, IIIF manifests and image captures,
// sorted by capture ID. File receipts reuse the validated parent description.
func Inventory(ctx context.Context, root string) ([]Page, error) {
	return inventory(ctx, root, true)
}

func inventory(ctx context.Context, root string, verifyImages bool) ([]Page, error) {
	var pages []Page
	parents := map[string]Page{}
	err := archives.VisitDescriptions(ctx, root, "", "", "", func(a archives.Archive, c archives.Receipt, i archives.Item) error {
		if a.ID != "icgc" && a.ID != "mdc" {
			return nil
		}
		p, err := manifestPage(root, a, c, i)
		if err != nil {
			return err
		}
		pages = append(pages, p)
		parents[p.ID] = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	type pin struct {
		id string
		entry
	}
	var files []pin
	err = visitEntries(ctx, root, func(id string, x entry) error {
		if x.File != nil {
			files = append(files, pin{id, x})
			return nil
		}
		p, err := parsePage(*x.Search, x.Data, id, x.Access)
		if err != nil {
			return err
		}
		pages = append(pages, p)
		parents[p.ID] = p
		return nil
	})
	if err != nil {
		return nil, err
	}
	remainingBytes, remainingPixels := 128<<20, 384000000
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		q := *f.File
		parent, ok := parents[q.Metadata]
		if !ok {
			return nil, fail("capture_not_found", "missing pinned image metadata")
		}
		p, err := selectRecord(parent, q)
		if err != nil {
			return nil, err
		}
		// The internal rights-only pass needs the association between identity
		// and digest, not the contents of any unrelated media.
		img := Image{SHA: q.SHA}
		if verifyImages {
			b, err := loadFile(root, folder, q.SHA+".jpg", imageLimit, q.SHA)
			if err != nil {
				return nil, err
			}
			w, h, err := dimensions(q, p.Rows[0])
			if err != nil {
				return nil, err
			}
			remainingBytes -= len(b)
			remainingPixels -= w * h
			if remainingBytes < 0 || remainingPixels < 0 {
				return nil, fail("budget_exceeded", "saved image inventory exceeds 128 MiB or 384 megapixels")
			}
			img, err = inspect(q, p, b, f.Access, f.Imported)
			if err != nil {
				return nil, err
			}
		}
		p.ID = f.id
		p.Image = &img
		pages = append(pages, p)
	}
	slices.SortFunc(pages, func(a, b Page) int { return strings.Compare(a.ID, b.ID) })
	return pages, ctx.Err()
}
