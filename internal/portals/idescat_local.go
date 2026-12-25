package portals

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type IdescatSearchRequest struct {
	Query    string `json:"query,omitempty" jsonschema:"Text in a Catalan title or dataset path."`
	Division string `json:"division,omitempty" jsonschema:"Exact territorial division, for example mun, at or cat."`
	Offset   int    `json:"offset,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}
type IdescatHit struct {
	DatasetID string            `json:"dataset_id"`
	CaptureID string            `json:"capture_id"`
	Title     string            `json:"title"`
	Division  string            `json:"division"`
	Selection *IdescatSelection `json:"selection,omitempty"`
	Filters   map[string]string `json:"filters,omitempty"`
	Cells     int               `json:"cells"`
}
type IdescatResults struct {
	Hits  []IdescatHit `json:"hits"`
	Total int          `json:"total"`
	Next  *int         `json:"next_offset,omitempty"`
}

func cubePage(offset, limit int) (int, error) {
	if limit == 0 {
		limit = 10
	}
	if limit < 1 || limit > 20 || offset < 0 || offset >= 20000 {
		return 0, fail("invalid_request", "expected an offset from 0 to 19999 and a limit from 1 to 20")
	}
	return limit, nil
}

// Search a dedicated bounded store. Every hit has passed ordinary page
// verification. Several captures of one table are distinct result entries.
func SearchIdescat(ctx context.Context, store string, q IdescatSearchRequest) (IdescatResults, error) {
	out := IdescatResults{Hits: []IdescatHit{}}
	limit, err := cubePage(q.Offset, q.Limit)
	if err != nil {
		return out, err
	}
	if q.Query != "" && !validInput(q.Query) || q.Division != "" && !idescatPath.MatchString(q.Division) || strings.Contains(q.Division, "/") {
		return out, fail("invalid_request", "invalid search or division")
	}
	f, err := os.Open(filepath.Join(store, pages))
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return out, fail("store_error", "cannot open local captures")
	}
	defer f.Close()
	entries, err := f.ReadDir(513)
	if err != nil && err != io.EOF {
		return out, err
	}
	tooLarge := fail("budget_exceeded", "use a dedicated Idescat store with at most 512 entries and 64 MiB of captures")
	if len(entries) > 512 {
		return out, tooLarge
	}
	var size int64
	query := catalog.Normalize(q.Query)
	for _, file := range entries {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		id, ok := strings.CutSuffix(file.Name(), ".json")
		if !ok || !snapshot.DigestPattern.MatchString(id) {
			continue
		}
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() {
			return out, fail("store_error", "invalid capture file")
		}
		size += info.Size()
		if size > 64<<20 {
			return out, tooLarge
		}
		page, err := Replay(ctx, store, Lookup{ID: id})
		if err != nil {
			return out, err
		}
		if page.Portal != "idescat" || page.Mode != "jsonstat_cells" {
			continue
		}
		d := page.Datasets[0]
		division := d.ID[strings.LastIndexByte(d.ID, '/')+1:]
		if q.Division != "" && division != q.Division || query != "" && !strings.Contains(catalog.Normalize(d.ID+" "+d.Title), query) {
			continue
		}
		out.Hits = append(out.Hits, IdescatHit{d.ID, id, d.Title, division, page.IdescatSelection, page.Request.Filters, *page.Total})
	}
	slices.SortFunc(out.Hits, func(a, b IdescatHit) int {
		if a.DatasetID == b.DatasetID {
			return strings.Compare(a.CaptureID, b.CaptureID)
		}
		return strings.Compare(a.DatasetID, b.DatasetID)
	})
	out.Total = len(out.Hits)
	end := min(q.Offset+limit, out.Total)
	out.Hits = out.Hits[min(q.Offset, end):end]
	if end < out.Total {
		out.Next = &end
	}
	return out, checkCubeOutput(out)
}

type IdescatReadRequest struct {
	CaptureID string `json:"capture_id"`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}
type IdescatPage struct {
	CaptureID string            `json:"capture_id"`
	DatasetID string            `json:"dataset_id"`
	Selection *IdescatSelection `json:"selection,omitempty"`
	Offset    int               `json:"offset"`
	Total     int               `json:"total"`
	Rows      []map[string]any  `json:"rows"`
	Next      *int              `json:"next_offset,omitempty"`
	Note      string            `json:"note"`
	Sources   []Source          `json:"sources"`
}

func ReadIdescat(ctx context.Context, store string, q IdescatReadRequest) (IdescatPage, error) {
	limit, err := cubePage(q.Offset, q.Limit)
	if err != nil {
		return IdescatPage{}, err
	}
	c, err := ReplayIdescatCube(ctx, store, Lookup{ID: q.CaptureID})
	if err != nil {
		return IdescatPage{}, err
	}
	end := min(q.Offset+limit, len(c.Rows))
	out := IdescatPage{CaptureID: q.CaptureID, DatasetID: c.Datasets[0].ID, Selection: c.IdescatSelection, Offset: q.Offset, Total: len(c.Rows), Rows: c.Rows[min(q.Offset, end):end], Note: c.Note, Sources: c.Sources}
	if end < out.Total {
		out.Next = &end
	}
	return out, checkCubeOutput(out)
}
func checkCubeOutput(out any) error {
	if b, err := json.Marshal(out); err != nil || len(b) > maxOutput {
		return fail("budget_exceeded", "reduce the number of Idescat results")
	}
	return nil
}
