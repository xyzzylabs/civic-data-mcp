// Package service defines the shared CLI and MCP operations.
package service

import (
	"context"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/observations"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/evidence"
	"github.com/xyzzylabs/civic-data-mcp/internal/version"
)

const Version = version.Version

type Request observations.Request
type Lookup observations.Lookup
type Exclusions = observations.Exclusions
type FreshCoverage = observations.FreshCoverage
type Coverage = observations.Coverage

type Receipt = evidence.Receipt

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }

func GetCoverage(root string, q Request) (Coverage, error) {
	return observations.GetCoverage(context.Background(), root, observations.Request(q))
}

func GetEvidence(root string, q Lookup) (Receipt, error) {
	return evidence.GetEvidence(context.Background(), root, evidence.Lookup(q))
}
