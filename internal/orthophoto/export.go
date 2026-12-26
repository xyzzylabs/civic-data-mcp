package orthophoto

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Read returns a replayed WMS receipt only after validating the approved
// period, canonical URL, frame dimensions, image digest and visible coverage.
func Read(ctx context.Context, root, id string) (Receipt, error) {
	r, _, err := load(ctx, root, id)
	return r, err
}

// VerifiedBytes rechecks the digest at export time. No path from a receipt
// is interpreted as a filesystem argument.
func VerifiedBytes(root string, r Receipt) ([]byte, error) {
	if !snapshot.DigestPattern.MatchString(r.SHA256) {
		return nil, changed
	}
	b, err := readLocal(root, r.SHA256+".jpg", maxJPEG)
	if err != nil || len(b) != r.Bytes || snapshot.Hash(b) != r.SHA256 {
		return nil, changed
	}
	return b, nil
}
