package service

import (
	"context"

	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/spatial"
)

type SpatialRequest = spatial.SpatialRequest
type Nearest = spatial.Nearest
type NoiseHour = spatial.NoiseHour
type BicingHour = spatial.BicingHour
type JoinedHour = spatial.JoinedHour
type Spatial = spatial.Spatial

type Period = spatial.Period
type CompareRequest = spatial.CompareRequest
type Comparison = spatial.Comparison

type Measures = spatial.Measures
type PeriodSummary = spatial.PeriodSummary
type Match = spatial.Match
type MatchedMeasures = spatial.MatchedMeasures

type RailContextRequest = spatial.RailContextRequest
type BikeContext = spatial.BikeContext
type ContextRow = spatial.ContextRow
type RailContext = spatial.RailContext

func QuerySpatial(root string, q SpatialRequest) (Spatial, error) {
	return spatial.QuerySpatial(root, q)
}

func ComparePeriods(root string, q CompareRequest) (Comparison, error) {
	return spatial.ComparePeriods(root, q)
}

func JoinRail(ctx context.Context, root, measurements string, q RailContextRequest) (RailContext, error) {
	return spatial.JoinRail(ctx, root, measurements, q)
}

func JoinSources(root string, q fusion.Request) (fusion.Result, error) {
	return spatial.JoinSources(root, q)
}
