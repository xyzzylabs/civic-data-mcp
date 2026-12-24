package acquire

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/bicing"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

type Engine struct {
	Pack  packs.Pack
	Other []packs.Pack
	fetch fetcher
}

func New(p packs.Pack) Engine { return Engine{Pack: p, fetch: download} }

type Request struct {
	Key     string `json:"source_key" jsonschema:"Reviewed source key from discover_sources"`
	Refresh bool   `json:"refresh,omitempty" jsonschema:"Fetch again and retain a changed, schema-checked publisher revision under its own digest. Never replaces existing snapshots or the reviewed pin."`
}

type Result struct {
	Key       string `json:"source_key"`
	Status    string `json:"status" jsonschema:"installed, cached, unchanged or revised"`
	ID        string `json:"snapshot_id"`
	DatasetID string `json:"dataset_id"`
	Digest    string `json:"sha256"`
	Expected  string `json:"expected_sha256"`
	Pinned    bool   `json:"matches_pin"`
	PinnedID  string `json:"pinned_snapshot_id,omitempty"`
	Fetched   bool   `json:"fetched"`
	Bytes     int64  `json:"bytes"`
	Rows      int    `json:"rows"`
}

// Only reuse snapshots made by the selected adapter with the same mapping.
// Sort by snapshot ID so identical pins always give a deterministic choice.
func versions(local []snapshot.Snapshot, s packs.Source) []snapshot.Snapshot {
	a := s.Adapter()
	var start time.Time
	if !a.WholeFile {
		start, _, _ = snapshot.Month(s.Month, a.Zone)
	}
	wanted, err := a.Describe(s.Input, start)
	if err != nil {
		return nil
	}
	transform := wanted.Transform
	if transform == "" {
		transform = snapshot.Transform
	}
	var found []snapshot.Snapshot
	for _, v := range local {
		m := v.Source
		if !m.Input.Synthetic && m.Input.File == s.Input.File && m.Input.URL == s.Input.URL && m.Input.Catalogue == s.Input.Catalogue && m.DatasetID == s.DatasetID && m.DeclaredMonth == s.Month && (m.Parser == wanted.Parser || bicing.AcceptsParser(m)) && m.Transform == transform && m.Publisher == wanted.Publisher && reflect.DeepEqual(m.Profile, s.Profile) {
			found = append(found, v)
		}
	}
	slices.SortFunc(found, func(x, y snapshot.Snapshot) int { return cmp.Compare(x.ID, y.ID) })
	return found
}

func (a Engine) Prepare(ctx context.Context, root string, q Request) (Result, error) {
	s, ok := a.Pack.Find(q.Key)
	if !ok {
		for _, city := range a.Other {
			s, ok = city.Find(q.Key)
			if ok {
				break
			}
		}
	}
	if !ok {
		return Result{}, fail("unknown_source", "use a source_key from discover_sources")
	}
	out := Result{Key: q.Key, DatasetID: s.DatasetID, Expected: s.Input.SHA256}
	all, err := snapshot.List(root)
	if err != nil {
		return out, err
	}
	existing := versions(all, s)
	for _, snap := range existing {
		if out.PinnedID == "" && snap.Source.Input.SHA256 == out.Expected {
			out.PinnedID = snap.ID
		}
	}
	result := func(status, id string, m snapshot.Manifest) Result {
		out.Status, out.ID, out.Digest, out.Bytes, out.Rows = status, id, m.Input.SHA256, m.Bytes, m.Counts.Rows
		out.Pinned = out.Expected == out.Digest
		if out.Pinned {
			out.PinnedID = id
		}
		return out
	}
	reuse := func(status, id string) (Result, error) {
		m, _, err := snapshot.LoadIndex(root, id)
		if err != nil {
			return out, err
		}
		return result(status, id, m), nil
	}
	if out.PinnedID != "" && !q.Refresh {
		return reuse("cached", out.PinnedID)
	}
	dir, err := os.MkdirTemp("", "civic-fetch-")
	if err != nil {
		return out, fail("storage_error", "cannot stage download")
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, s.Input.File)
	f, err := os.OpenFile(path, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return out, fail("storage_error", "cannot stage file")
	}
	h := sha256.New()
	final, err := a.fetch(ctx, s.Input.URL, io.MultiWriter(f, h), 128<<20)
	closeErr := f.Close()
	if err != nil {
		return out, err
	}
	if closeErr != nil {
		return out, fail("storage_error", "cannot close staged file")
	}
	out.Fetched = true
	digest := hex.EncodeToString(h.Sum(nil))
	if !q.Refresh && digest != out.Expected {
		return out, fail("digest_mismatch", "publisher bytes differ from the reviewed pin. Explicit refresh is required to import a new revision")
	}
	for _, snap := range existing {
		if snap.Source.Input.SHA256 == digest {
			return reuse("unchanged", snap.ID)
		}
	}
	if ctx.Err() != nil {
		return out, fail("fetch_failed", "operation cancelled")
	}
	s.Input.SHA256 = digest
	b, err := json.Marshal(map[string]any{"access_date": time.Now().UTC().Format(time.DateOnly), "inputs": []snapshot.Pin{s.Input}})
	manifest := filepath.Join(dir, ".pins.json")
	if err != nil || os.WriteFile(manifest, b, 0600) != nil {
		return out, fail("storage_error", "cannot stage digest")
	}
	adapter := s.Adapter()
	describe := adapter.Describe
	adapter.Describe = func(pin snapshot.Pin, t time.Time) (snapshot.Manifest, error) {
		m, err := describe(pin, t)
		m.FinalURL = final
		return m, err
	}
	v, err := snapshot.Import(root, manifest, path, s.Month, adapter)
	if err != nil {
		return out, err
	}
	status := "installed"
	if digest != out.Expected {
		status = "revised"
	}
	return result(status, v.ID, v.Source), nil
}
