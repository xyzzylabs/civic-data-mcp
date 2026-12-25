package gauges

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/mobility"
)

type GaugeResult struct {
	Result
	EvidenceID string `json:"evidence_id"`
}

// ReadWithEvidence preserves the native reader hashes and adds a locator
// that can be replayed by the full service.
func ReadWithEvidence(ctx context.Context, root string, q Request) (GaugeResult, error) {
	v, err := Read(ctx, root, q)
	if err != nil {
		return GaugeResult{}, err
	}
	id, err := mobility.ID("read_mobility_gauges", v.Request, v)
	return GaugeResult{v, id}, err
}
