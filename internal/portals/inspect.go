package portals

import (
	"context"
	"encoding/json"
	"reflect"
)

// ReplayFileSlice changes only offset and limit on a verified static file.
// The adapter must request exactly the same bytes from the same URLs. It
// cannot expand an API response, issue a new request or widen the projection.
func ReplayFileSlice(ctx context.Context, store string, page Result, offset, limit int) (Result, error) {
	if (page.Mode != "csv" && page.Mode != "geojson" && page.Mode != "json") || page.Total == nil || offset < 0 || offset >= 100000 || limit < 1 || limit > 1000 {
		return Result{}, fail("invalid_request", "expected a bounded slice of a verified static file")
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	b, err := historyBytes(store, pages, page.CaptureID, maxCapture)
	if err != nil {
		return Result{}, err
	}
	var c capture
	mismatch := fail("digest_mismatch", "file query differs from the original capture")
	if json.Unmarshal(b, &c) != nil || c.Version != version || len(c.Inputs) != 2 || resultHash(page) != c.ResultHash || !reflect.DeepEqual(c.Request, page.Request) {
		return Result{}, mismatch
	}
	q := page.Request
	q.Offset, q.Limit = offset, limit
	adapter := route(q.Portal)
	if adapter == nil {
		return Result{}, mismatch
	}
	cursor := 0
	fetch := func(ctx context.Context, url string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if cursor >= len(c.Inputs) || !validInputPayload(q, url, c.Inputs[cursor], cursor == 0) {
			return nil, mismatch
		}
		data := c.Inputs[cursor].Data
		cursor++
		return data, nil
	}
	out, err := adapter(ctx, "query", q, fetch)
	if err != nil {
		return Result{}, err
	}
	if cursor != len(c.Inputs) || out.Mode != page.Mode || !reflect.DeepEqual(out.Datasets, page.Datasets) || out.Total == nil ||
		*out.Total != *page.Total || *out.Total > 100000 || len(out.Rows) != min(limit, max(0, *page.Total-offset)) || out.More != (offset+len(out.Rows) < *page.Total) {
		return Result{}, mismatch
	}
	out.Request, out.Version, out.Portal, out.CaptureID, out.Sources = q, page.Version, page.Portal, page.CaptureID, page.Sources
	if out.More {
		out.NextOffset = count(offset + len(out.Rows))
	}
	return out, nil
}
