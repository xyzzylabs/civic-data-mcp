package portals

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const sampleDir = "portal-samples"
const sampleVersion = "portal-sample/v1"

// Keep larger operator samples separate from public query pages. Their raw
// responses can exceed the normal MCP response limit and remain local.
type sampleFile struct {
	Version    string  `json:"version"`
	Seed       Seed    `json:"seed"`
	Metadata   []byte  `json:"metadata"`
	Request    Request `json:"request"`
	Source     Source  `json:"source"`
	Data       []byte  `json:"data"`
	ResultHash string  `json:"result_sha256"`
}

func SaveSample(ctx context.Context, store string, s Seed, p Result, b []byte) (string, error) {
	if len(p.Sources) != 2 || len(p.Rows) == 0 {
		return "", fail("invalid_request", "expected a nonempty expansion with two receipts")
	}
	verified, err := ReplayExpanded(ctx, s, p.Request, p.Sources[1], b)
	if err != nil {
		return "", err
	}
	if resultHash(verified) != resultHash(p) {
		return "", fail("digest_mismatch", "expanded result does not match the sample")
	}
	s.Options = []Request{p.Request}
	rec := sampleFile{sampleVersion, s, s.Metadata, p.Request, p.Sources[1], b, resultHash(p)}
	data, err := json.Marshal(rec)
	if err != nil || len(data) > maxCapture {
		return "", fail("budget_exceeded", "expanded sample too large")
	}
	id := snapshot.Hash(data)
	dir := filepath.Join(store, sampleDir)
	diskErr := fail("store_error", "cannot install local expansion")
	if os.MkdirAll(dir, 0700) != nil {
		return "", diskErr
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return "", diskErr
	}
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return "", diskErr
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil || closeErr != nil || os.Chmod(f.Name(), 0400) != nil {
		return "", diskErr
	}
	if err = os.Link(f.Name(), filepath.Join(dir, id+".json")); err != nil && !os.IsExist(err) {
		return "", diskErr
	}
	if _, err := ReadSample(ctx, store, id); err != nil {
		return "", err
	}
	return id, nil
}

func ReadSample(ctx context.Context, store, id string) (Result, error) {
	if !snapshot.DigestPattern.MatchString(id) {
		return Result{}, fail("invalid_request", "invalid sample ID")
	}
	missing := fail("sample_not_found", "expanded sample unavailable")
	mismatch := fail("digest_mismatch", "expanded sample or reconstructed result differs")
	dir := filepath.Join(store, sampleDir)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return Result{}, missing
	}
	file := filepath.Join(dir, id+".json")
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return Result{}, missing
	}
	f, err := os.Open(file)
	if err != nil {
		return Result{}, missing
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxCapture+1))
	var rec sampleFile
	if err != nil || len(b) > maxCapture || snapshot.Hash(b) != id || json.Unmarshal(b, &rec) != nil || rec.Version != sampleVersion {
		return Result{}, mismatch
	}
	rec.Seed.Metadata = rec.Metadata
	p, err := ReplayExpanded(ctx, rec.Seed, rec.Request, rec.Source, rec.Data)
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if err != nil || resultHash(p) != rec.ResultHash {
		return Result{}, mismatch
	}
	return p, nil
}
