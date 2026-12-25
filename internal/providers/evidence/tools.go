// Package evidenceprovider defines the offline evidence tools.
package evidenceprovider

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/evidence"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func GetEvidence() module.Tool {
	return contracts.Contextual("get_evidence", "Verify and reconstruct a local receipt from its evidence ID, including source, exclusions and processing versions.", evidence.GetEvidence)
}

func Tools() []module.Tool { return []module.Tool{GetEvidence()} }
