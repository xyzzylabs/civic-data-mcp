package service

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/gauges"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/traffic"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/flows"
)

type FlowResult = flows.FlowResult
type TrafficResult = traffic.TrafficResult
type GaugeResult = gauges.GaugeResult

func readFlows(ctx context.Context, root string, q flows.Request) (FlowResult, error) {
	return flows.ReadWithEvidence(ctx, root, q)
}

func readTraffic(ctx context.Context, root string, q traffic.Request) (TrafficResult, error) {
	return traffic.ReadWithEvidence(ctx, root, q)
}

func readGauges(ctx context.Context, root string, q gauges.Request) (GaugeResult, error) {
	return gauges.ReadWithEvidence(ctx, root, q)
}
