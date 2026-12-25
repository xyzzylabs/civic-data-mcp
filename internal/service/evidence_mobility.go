package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/flows"
	"github.com/xyzzylabs/civic-data-mcp/internal/gauges"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/traffic"
)

// Keep the publishers' native result and page hashes unchanged. The locator
// pins the entire reader response, including its inputs and processing rules.
type FlowResult struct {
	flows.Result
	EvidenceID string `json:"evidence_id"`
}

type TrafficResult struct {
	traffic.Result
	EvidenceID string `json:"evidence_id"`
}

type GaugeResult struct {
	gauges.Result
	EvidenceID string `json:"evidence_id"`
}

func mobilityID(tool string, query, result any) (string, error) {
	b, err := json.Marshal(query)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	id := "mob1." + tool + "." + base64.RawURLEncoding.EncodeToString(b) + "." + snapshot.Hash(out)
	if len(id) > 2048 {
		return "", fail("budget_exceeded", "mobility evidence ID exceeds lookup budget")
	}
	return id, nil
}

func readFlows(ctx context.Context, root string, q flows.Request) (FlowResult, error) {
	v, err := flows.Read(ctx, root, q)
	if err != nil {
		return FlowResult{}, err
	}
	id, err := mobilityID("read_mobility_flows", v.Evidence.Query, v)
	return FlowResult{v, id}, err
}

func readTraffic(ctx context.Context, root string, q traffic.Request) (TrafficResult, error) {
	v, err := traffic.Read(ctx, root, q)
	if err != nil {
		return TrafficResult{}, err
	}
	id, err := mobilityID("read_traffic", v.Evidence.Request, v)
	return TrafficResult{v, id}, err
}

func readGauges(ctx context.Context, root string, q gauges.Request) (GaugeResult, error) {
	v, err := gauges.Read(ctx, root, q)
	if err != nil {
		return GaugeResult{}, err
	}
	id, err := mobilityID("read_mobility_gauges", v.Request, v)
	return GaugeResult{v, id}, err
}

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
	var t Tool
	switch parts[1] {
	case "read_mobility_flows":
		t = contextual(parts[1], "", readFlows)
	case "read_traffic":
		t = contextual(parts[1], "", readTraffic)
	case "read_mobility_gauges":
		t = contextual(parts[1], "", readGauges)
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
