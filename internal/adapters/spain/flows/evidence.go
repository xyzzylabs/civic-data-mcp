package flows

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/mobility"
)

type FlowResult struct {
	Result
	EvidenceID string `json:"evidence_id"`
}

// ReadWithEvidence preserves the native reader hashes and adds a locator
// that can be replayed by the full service.
func ReadWithEvidence(ctx context.Context, root string, q Request) (FlowResult, error) {
	v, err := Read(ctx, root, q)
	if err != nil {
		return FlowResult{}, err
	}
	id, err := mobility.ID("read_mobility_flows", v.Evidence.Query, v)
	return FlowResult{v, id}, err
}
