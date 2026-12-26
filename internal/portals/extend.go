package portals

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// ExpansionSeed derives a query only from a replayable catalog capture.
// The second HTTP call always goes through an allowlisted data adapter.
func ExpansionSeed(ctx context.Context, root, id string) (Seed, error) {
	p, err := Replay(ctx, root, Lookup{ID: id})
	if err != nil {
		return Seed{}, err
	}
	q := p.Request
	supported := p.Mode == "socrata" || p.Mode == "ckan_datastore" || p.Mode == "ods_records" && odsHosts[p.Portal] != ""
	if !supported || len(p.Sources) != 2 || len(p.Datasets) != 1 ||
		q.Offset != 0 || len(q.Filters) > 0 || q.GroupBy != "" || p.Sources[0].Extract == nil {
		return Seed{}, fail("unsupported_expansion", "requires a first-page CKAN, Socrata or Explore record catalog capture")
	}
	b, err := historyBytes(root, pages, id, maxCapture)
	if err != nil {
		return Seed{}, err
	}
	var c capture
	if json.Unmarshal(b, &c) != nil || len(c.Inputs) != 2 {
		return Seed{}, fail("digest_mismatch", "invalid seed capture")
	}
	source := p.Sources[0]
	source.Extract = nil
	return Seed{Portal: p.Portal, Route: p.Mode, DatasetID: q.DatasetID, Title: p.Datasets[0].Title, URL: p.Datasets[0].URL, Metadata: c.Inputs[0].Data, MetadataSource: source, Options: []Request{q}}, nil
}

// CopySample copies the exact private receipt only after an adapter replay.
// Verify the destination as well, including any pre-existing file.
func CopySample(ctx context.Context, from, root, id string) (Result, error) {
	p, err := ReadSample(ctx, from, id)
	if err != nil {
		return Result{}, err
	}
	if filepath.Clean(from) == filepath.Clean(root) {
		return p, nil
	}
	b, err := historyBytes(from, sampleDir, id, maxCapture)
	if err != nil {
		return Result{}, err
	}
	if snapshot.Hash(b) != id {
		return Result{}, fail("digest_mismatch", "different sample bytes")
	}
	if _, err = putHistoryBytes(root, sampleDir, b, maxCapture); err != nil {
		return Result{}, err
	}
	return ReadSample(ctx, root, id)
}

// HistoryURL returns only an adapter-generated, validated public address.
func HistoryURL(base Result, h HistoryQuery) (string, error) { return historyURL(base, h) }

// CapturePrefix records the actual address even if the request fails.
func (e *Engine) CapturePrefix(ctx context.Context, root string, s Seed, q Request) (Result, string, string, error) {
	var url string
	p, b, err := expanded(ctx, s, q, func(ctx context.Context, raw string) (payload, error) {
		url = raw
		return e.download(ctx, raw)
	})
	if err != nil {
		return Result{}, "", url, err
	}
	id, err := SaveSample(ctx, root, s, p, b)
	return p, id, url, err
}
