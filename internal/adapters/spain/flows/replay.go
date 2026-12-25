package flows

import (
	"context"
	"encoding/json"
	"path/filepath"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// MaxTripBytes is the compressed size cap for one complete archive.
const MaxTripBytes = maxTripFile

// ReplayFiles limits portable inputs to the exact fixed names used at import.
func (m Manifest) ReplayFiles() (map[string]string, error) {
	if err := m.validate(); err != nil {
		return nil, err
	}
	parts := map[string]string{}
	for _, f := range m.files() {
		parts[f.name] = f.pin.SHA256
	}
	return parts, nil
}

// VerifyRebuild regenerates every flow cell in an isolated extracted store.
// A correctly pinned response for one page alone cannot verify the other cells.
func VerifyRebuild(ctx context.Context, root, id string) error {
	original, err := load(ctx, root, id)
	if err != nil {
		return err
	}
	rebuilt, err := build(ctx, filepath.Join(root, "flows", id), original.Inputs)
	if err != nil {
		return err
	}
	b, err := json.Marshal(rebuilt)
	if err != nil || snapshot.Hash(b) != id {
		return &snapshot.Error{Code: "digest_mismatch", Message: "flow index differs from a fresh build of the source inputs"}
	}
	return nil
}
