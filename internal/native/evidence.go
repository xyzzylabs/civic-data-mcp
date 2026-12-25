// Package native reads pinned snapshot metadata and rows, compares versions
// and verifies the receipts produced by those operations.
package native

import (
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

type Receipt struct {
	Diff         *DiffResult         `json:"diff,omitempty"`
	Data         *DataPage           `json:"data,omitempty"`
	Description  *Description        `json:"description,omitempty"`
	Additional   []snapshot.Snapshot `json:"additional_sources,omitempty"`
	Version      string              `json:"version"`
	SnapshotID   string              `json:"snapshot_id"`
	EvidenceID   string              `json:"evidence_id"`
	Source       snapshot.Manifest   `json:"source,omitzero"`
	ResultSHA256 string              `json:"result_sha256"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

// GetEvidence reconstructs only native receipts and verifies the original ID.
func GetEvidence(root, id string) (Receipt, error) {
	if len(id) <= 2048 {
		prefix, _, _ := strings.Cut(id, ".")
		switch prefix {
		case "ds1", "tbl1":
			return sourceEvidence(root, id)
		case "dif1":
			return diffEvidence(root, id)
		}
	}
	return Receipt{}, fail("evidence_unavailable", "invalid or unknown native receipt")
}
