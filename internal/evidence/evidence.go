// Package evidence dispatches opaque local receipt IDs to offline readers.
// It has no dependency on a configured application or provider registry.
package evidence

import (
	"context"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/observations"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/native"
	"github.com/xyzzylabs/civic-data-mcp/internal/spatial"
	"github.com/xyzzylabs/civic-data-mcp/internal/weatherquery"
)

type Lookup observations.Lookup

type Receipt struct {
	Flows           *FlowResult                   `json:"mobility_flows,omitempty"`
	Traffic         *TrafficResult                `json:"traffic,omitempty"`
	Gauges          *GaugeResult                  `json:"mobility_gauges,omitempty"`
	Diff            *native.DiffResult            `json:"diff,omitempty"`
	Join            *fusion.Result                `json:"join,omitempty"`
	Data            *native.DataPage              `json:"data,omitempty"`
	Description     *native.Description           `json:"description,omitempty"`
	Comparison      *spatial.Comparison           `json:"comparison,omitempty"`
	WeatherCoverage *weatherquery.WeatherCoverage `json:"weather_coverage,omitempty"`
	Spatial         *spatial.Spatial              `json:"spatial,omitempty"`
	Additional      []snapshot.Snapshot           `json:"additional_sources,omitempty"`
	Version         string                        `json:"version"`
	SnapshotID      string                        `json:"snapshot_id"`
	EvidenceID      string                        `json:"evidence_id"`
	Source          snapshot.Manifest             `json:"source,omitzero"`
	ResultSHA256    string                        `json:"result_sha256"`
	Result          *observations.Coverage        `json:"result,omitempty"`
	History         *observations.History         `json:"history,omitempty"`
	StatusSource    *snapshot.Manifest            `json:"status_source,omitempty"`
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

// GetEvidence accepts IDs only. Neither paths nor reader names are caller options.
func GetEvidence(ctx context.Context, root string, q Lookup) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if len(q.EvidenceID) > 2048 {
		return Receipt{}, fail("evidence_unavailable", "invalid evidence ID")
	}
	prefix, _, _ := strings.Cut(q.EvidenceID, ".")
	switch prefix {
	case "mob1":
		return mobilityEvidence(ctx, root, q.EvidenceID)
	case "dif1", "ds1", "tbl1":
		r, err := native.GetEvidence(root, q.EvidenceID)
		if err != nil {
			return Receipt{}, err
		}
		return Receipt{Version: r.Version, SnapshotID: r.SnapshotID, EvidenceID: r.EvidenceID, Source: r.Source,
			ResultSHA256: r.ResultSHA256, Additional: r.Additional, Data: r.Data, Description: r.Description, Diff: r.Diff}, nil
	case "jn1", "cmp1", "geo1":
		return spatialEvidence(ctx, root, q)
	case "wx1":
		return weatherEvidence(root, q.EvidenceID)
	}

	r, err := observations.GetEvidence(ctx, root, observations.Lookup(q))
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Version: r.Version, SnapshotID: r.SnapshotID, EvidenceID: r.EvidenceID, Source: r.Source,
		ResultSHA256: r.ResultSHA256, Result: r.Result, History: r.History, StatusSource: r.StatusSource}, nil
}

func spatialEvidence(ctx context.Context, root string, q Lookup) (Receipt, error) {
	r, err := spatial.GetEvidence(ctx, root, spatial.Lookup(q))
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Version: r.Version, SnapshotID: r.SnapshotID, EvidenceID: r.EvidenceID, Source: r.Source,
		ResultSHA256: r.ResultSHA256, Additional: r.Additional, Join: r.Join, Spatial: r.Spatial, Comparison: r.Comparison}, nil
}

func weatherEvidence(root, id string) (Receipt, error) {
	r, err := weatherquery.GetEvidence(root, weatherquery.Lookup{EvidenceID: id})
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Version: r.Version, SnapshotID: r.SnapshotID, EvidenceID: r.EvidenceID, Source: r.Source, WeatherCoverage: r.WeatherCoverage, ResultSHA256: r.ResultSHA256}, nil
}
