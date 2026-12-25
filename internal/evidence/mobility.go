package evidence

import (
	"context"
	"encoding/base64"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/gauges"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/traffic"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/flows"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

type FlowResult = flows.FlowResult
type TrafficResult = traffic.TrafficResult
type GaugeResult = gauges.GaugeResult

// The ID is untrusted. Only the three fixed offline readers may execute,
// with the same argument schema as a direct call. Require canonical round
// trip equality including the tool name, normalized request and digest.
func mobilityEvidence(ctx context.Context, root, id string) (Receipt, error) {
	invalid := fail("evidence_unavailable", "invalid or changed mobility evidence")
	if len(id) > 2048 {
		return Receipt{}, invalid
	}
	parts := strings.Split(id, ".")
	if len(parts) != 4 || !snapshot.DigestPattern.MatchString(parts[3]) {
		return Receipt{}, invalid
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(parts[2])
	if err != nil {
		return Receipt{}, invalid
	}
	var t module.Tool
	switch parts[1] {
	case "read_mobility_flows":
		t = contracts.Contextual(parts[1], "", flows.ReadWithEvidence, contracts.Mobility)
	case "read_traffic":
		t = contracts.Contextual(parts[1], "", traffic.ReadWithEvidence, contracts.Mobility)
	case "read_mobility_gauges":
		t = contracts.Contextual(parts[1], "", gauges.ReadWithEvidence, contracts.Mobility)
	default:
		return Receipt{}, invalid
	}
	value, err := t.RunContext(ctx, root, b)
	if err != nil {
		return Receipt{}, err
	}
	r := Receipt{Version: "get_evidence/v1", ResultSHA256: parts[3]}
	switch v := value.(type) {
	case FlowResult:
		r.SnapshotID, r.EvidenceID, r.Flows = v.Evidence.Query.SnapshotID, v.EvidenceID, &v
	case TrafficResult:
		r.SnapshotID, r.EvidenceID, r.Traffic = v.Evidence.Request.SnapshotID, v.EvidenceID, &v
	case GaugeResult:
		r.SnapshotID, r.EvidenceID, r.Gauges = v.Request.InventoryID, v.EvidenceID, &v
	}
	if r.EvidenceID != id {
		return Receipt{}, invalid
	}
	return r, nil
}
