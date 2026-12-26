package indicators

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
)

const (
	findEntryLimit  = 256
	findSampleBytes = 64 << 20
	findRowLimit    = 64_000
)

type sampleWindow struct {
	IDs       []string
	Pages     []portals.Result
	Ambiguous bool
}

// Default only an unambiguous collection. Keep explicit pins usable in stores
// containing several catalogs or more directories than a single call accepts.
// Collection and selection still verify the contents of all requested pins.
func findScope(root string, q *SelectionQuery) error {
	if q.CatalogID == "" {
		ids, err := localIDs(root, "portal-catalogs", ".json", findEntryLimit)
		if err != nil {
			return err
		}
		if len(ids) != 1 {
			return invalid("supply catalog_id or install exactly one portal catalog")
		}
		q.CatalogID = ids[0]
	}
	if !snapshot.DigestPattern.MatchString(q.CatalogID) {
		return invalid("invalid catalog_id")
	}
	if len(q.Directories) == 0 {
		ids, err := localIDs(root, "source-directories", "", findEntryLimit)
		if err != nil {
			return err
		}
		if len(ids) > 24 {
			return invalid("supply directory_ids to select at most 24 publisher documents")
		}
		q.Directories = ids
	}
	scope := Scope{CatalogID: q.CatalogID, Directories: q.Directories}
	return scope.validate()
}

// The metadata receipt includes the parent catalog digest and any extract.
// ReplayExpanded binds each data URL (including its order) to the route and
// request. Offset is the only query parameter allowed to vary across pages.
func windowKey(p portals.Result) (string, error) {
	q := p.Request
	q.Offset = 0
	return seal(struct {
		Request       portals.Request
		NoFilters     bool // validateValuePage distinguishes nil from an empty map
		Metadata      portals.Source
		Mode, DataDay string
	}{q, q.Filters == nil, p.Sources[0], p.Mode, p.Sources[1].AccessDate})
}

func findInventory(ctx context.Context, root string) ([]sampleWindow, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	const folder = "portal-samples"
	ids, err := localIDs(root, folder, ".json", findEntryLimit)
	if err != nil {
		return nil, err
	}
	type page struct {
		key, id string
		result  portals.Result
	}
	pages := make([]page, 0, len(ids))
	remaining := int64(findSampleBytes)
	rows := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := charge(filepath.Join(root, folder, id+".json"), &remaining); err != nil {
			return nil, err
		}
		p, err := portals.ReadSample(ctx, root, id)
		if err != nil {
			return nil, err
		}
		if len(p.Sources) != 2 || len(p.Rows) == 0 {
			return nil, fail("invalid_store", "expected a nonempty expansion with two receipts")
		}
		rows += len(p.Rows)
		if rows > findRowLimit {
			return nil, fail("budget_exceeded", "use a smaller collection of expanded samples")
		}
		key, err := windowKey(p)
		if err != nil {
			return nil, err
		}
		pages = append(pages, page{key, id, p})
	}

	// Retain gaps and competing captures for the caller. Their presence
	// must never turn a partial series into a complete one.
	slices.SortFunc(pages, func(a, b page) int {
		return cmp.Or(cmp.Compare(a.key, b.key), cmp.Compare(a.result.Request.Offset, b.result.Request.Offset), cmp.Compare(a.id, b.id))
	})
	var out []sampleWindow
	for i, p := range pages {
		if i == 0 || p.key != pages[i-1].key {
			out = append(out, sampleWindow{})
		} else if p.result.Request.Offset == pages[i-1].result.Request.Offset {
			out[len(out)-1].Ambiguous = true
		}
		w := &out[len(out)-1]
		w.IDs = append(w.IDs, p.id)
		w.Pages = append(w.Pages, p.result)
	}
	return out, ctx.Err()
}
