package portals

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// A portal capture is a bounded query page and its exact HTTP inputs.
// Keep it separate from operator-reviewed analytical snapshots.
type capture struct {
	Version    string    `json:"version"`
	Request    Request   `json:"request"`
	Inputs     []payload `json:"inputs"`
	ResultHash string    `json:"result_sha256"`
}
type Lookup struct {
	ID string `json:"capture_id"`
}

const pages = "portal-pages"
const maxCapture = 34 << 20

func resultHash(r Result) string {
	r.CaptureID = ""
	b, _ := json.Marshal(r)
	return snapshot.Hash(b)
}

func (e *Engine) Capture(ctx context.Context, store string, q Request) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	out, in, err := execute(ctx, "query", q, e.download)
	if err != nil {
		return Result{}, err
	}
	return save(store, out, in)
}

func save(store string, out Result, in []payload) (Result, error) {
	b, err := json.Marshal(capture{version, out.Request, in, resultHash(out)})
	if err != nil || len(b) > maxCapture {
		return Result{}, fail("budget_exceeded", "portal capture too large")
	}
	return installCapture(store, out, b)
}

// CopyCapture verifies a source page before installing its exact receipt
// into the combined store. Never rewrite a capture from its projected rows.
func CopyCapture(ctx context.Context, from, store, id string) (Result, error) {
	p, err := Replay(ctx, from, Lookup{ID: id})
	if err != nil {
		return Result{}, err
	}
	if filepath.Clean(from) == filepath.Clean(store) {
		return p, nil
	}
	f, err := os.Open(filepath.Join(from, pages, id+".json"))
	if err != nil {
		return Result{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCapture+1))
	if err != nil || len(b) > maxCapture || snapshot.Hash(b) != id {
		return Result{}, fail("digest_mismatch", "capture changed during copy")
	}
	return installCapture(store, p, b)
}
func installCapture(store string, out Result, b []byte) (Result, error) {
	id := snapshot.Hash(b)
	dir := filepath.Join(store, pages)
	diskErr := fail("store_error", "cannot write private portal capture")
	if os.MkdirAll(dir, 0700) != nil {
		return Result{}, diskErr
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return Result{}, diskErr
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return Result{}, diskErr
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Chmod(f.Name(), 0400) != nil {
		return Result{}, diskErr
	}
	if err = os.Link(f.Name(), filepath.Join(dir, id+".json")); err != nil {
		if !os.IsExist(err) {
			return Result{}, diskErr
		}
		// A concurrent install is accepted only if it replays exactly.
		return Replay(context.Background(), store, Lookup{id})
	}
	out.CaptureID = id
	return out, nil
}

func Replay(ctx context.Context, store string, q Lookup) (Result, error) {
	return replay(ctx, store, q, false)
}

func replay(ctx context.Context, store string, q Lookup, cube bool) (Result, error) {
	return replayWith(ctx, store, q, cube, nil)
}
func replayWith(ctx context.Context, store string, q Lookup, cube bool, rt *RTRequest) (Result, error) {
	return reconstruct(ctx, store, q, cube, rt, false)
}

// FullRT verifies a capture, then decodes the complete saved message for local
// analysis. The captured projection and pagination apply only to the receipt.
// Callers must bound output before exposing it over CLI or MCP.
func FullRT(ctx context.Context, store, id string) (Result, error) {
	return reconstruct(ctx, store, Lookup{ID: id}, false, nil, true)
}

func reconstruct(ctx context.Context, store string, q Lookup, cube bool, rt *RTRequest, full bool) (Result, error) {
	if !snapshot.DigestPattern.MatchString(q.ID) {
		return Result{}, fail("invalid_request", "expected a portal capture ID")
	}
	missing := fail("capture_not_found", "local portal capture unavailable")
	mismatch := fail("digest_mismatch", "portal inputs or reconstructed result differ from the capture")
	dir := filepath.Join(store, pages)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return Result{}, missing
	}
	name := filepath.Join(dir, q.ID+".json")
	info, err = os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return Result{}, missing
	}
	f, err := os.Open(name)
	if err != nil {
		return Result{}, missing
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCapture+1))
	if err != nil || len(b) > maxCapture || snapshot.Hash(b) != q.ID {
		return Result{}, mismatch
	}
	var c capture
	if json.Unmarshal(b, &c) != nil || c.Version != version || len(c.Inputs) > maxCalls {
		return Result{}, mismatch
	}
	if c.Request.Portal == "fgc" && len(c.Inputs) == 2 && c.Request.ResourceID == "" {
		ctx = context.WithValue(ctx, legacyFGCPointer{}, true)
	}
	i := 0
	read := func(_ context.Context, raw string) (payload, error) {
		if i >= len(c.Inputs) {
			return payload{}, mismatch
		}
		p := c.Inputs[i]
		i++
		if !validInputPayload(c.Request, raw, p, i == 1) {
			return payload{}, mismatch
		}
		return p, nil
	}
	out, _, err := execute(ctx, "query", c.Request, read)
	if err != nil || i != len(c.Inputs) || resultHash(out) != c.ResultHash {
		return Result{}, mismatch
	}
	if full {
		spec, ok := rtSpec(out.Portal, out.Request.DatasetID)
		if !ok || out.Realtime == nil || len(c.Inputs) == 0 {
			return Result{}, fail("invalid_request", "expected a decoded GTFS-RT capture")
		}
		rows, _, err := decodeRT(c.Inputs[len(c.Inputs)-1].Data, out.Realtime.Encoding, spec)
		if err != nil || len(rows) != out.Realtime.Rows {
			return Result{}, mismatch
		}
		out.Rows, out.CaptureID, out.Total, out.More, out.NextOffset = rows, q.ID, count(len(rows)), false, nil
		return out, nil
	}
	if rt != nil {
		if out.Realtime == nil {
			return Result{}, fail("invalid_request", "expected a decoded GTFS-RT capture")
		}
		next := c.Request
		next.Filters, next.Columns, next.Limit, next.Offset = rt.Filters, rt.Columns, rt.Limit, rt.Offset
		i = 0
		result, _, err := execute(ctx, "query", next, read)
		if err != nil {
			return Result{}, err
		}
		if i != len(c.Inputs) || result.Realtime == nil {
			return Result{}, mismatch
		}
		result.Realtime.SourceCaptureID = q.ID
		return result, nil
	}
	out.CaptureID = q.ID
	if cube {
		return expandIdescat(ctx, out, c.Inputs)
	}
	return out, nil
}
