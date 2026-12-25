package traffic

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/mobility"
)

type TrafficResult struct {
	Result
	EvidenceID string `json:"evidence_id"`
}

// ReadWithEvidence preserves the native reader hashes and adds a locator
// that can be replayed by the full service.
func ReadWithEvidence(ctx context.Context, root string, q Request) (TrafficResult, error) {
	v, err := Read(ctx, root, q)
	if err != nil {
		return TrafficResult{}, err
	}
	id, err := mobility.ID("read_traffic", v.Evidence.Request, v)
	return TrafficResult{v, id}, err
}
