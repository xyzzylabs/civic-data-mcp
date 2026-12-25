// Package spatial joins local observations, railway anchors and dataset layers
// and verifies the receipts issued for spatial queries and period comparisons.
package spatial

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/hourly"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
)

type Lookup hourly.Lookup

// Receipt preserves the original get_evidence wire format for these operations.
type Receipt struct {
	Join         *fusion.Result      `json:"join,omitempty"`
	Comparison   *Comparison         `json:"comparison,omitempty"`
	Spatial      *Spatial            `json:"spatial,omitempty"`
	Additional   []snapshot.Snapshot `json:"additional_sources,omitempty"`
	Version      string              `json:"version"`
	SnapshotID   string              `json:"snapshot_id"`
	EvidenceID   string              `json:"evidence_id"`
	Source       snapshot.Manifest   `json:"source,omitzero"`
	ResultSHA256 string              `json:"result_sha256"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

// GetEvidence reconstructs a spatial receipt from verified local inputs only.
func GetEvidence(ctx context.Context, root string, q Lookup) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	id := q.EvidenceID
	if len(id) > 2048 {
		return Receipt{}, fail("evidence_unavailable", "invalid or unknown spatial receipt")
	}
	prefix, payload, _ := strings.Cut(id, ".")
	switch prefix {
	case "geo1":
		return replay(root, id, payload, "invalid or unknown spatial receipt", spatialReceipt)
	case "cmp1":
		return replay(root, id, payload, "invalid or unknown comparison receipt", comparisonReceipt)
	case "jn1":
		return replay(root, id, payload, "invalid join receipt", joinReceipt)
	default:
		return Receipt{}, fail("evidence_unavailable", "invalid or unknown spatial receipt")
	}
}

// Compare the entire regenerated ID, binding both the normalized request and
// the result digest to the verified local sources.
func replay[Q any](root, id, payload, message string, run func(string, Q) (Receipt, error)) (Receipt, error) {
	encoded, digest, ok := strings.Cut(payload, ".")
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	var q Q
	if !ok || !snapshot.DigestPattern.MatchString(digest) || err != nil || json.Unmarshal(raw, &q) != nil {
		return Receipt{}, fail("evidence_unavailable", message)
	}
	r, err := run(root, q)
	if err != nil {
		return Receipt{}, err
	}
	if id != r.EvidenceID {
		return Receipt{}, fail("evidence_unavailable", message)
	}
	return r, nil
}
