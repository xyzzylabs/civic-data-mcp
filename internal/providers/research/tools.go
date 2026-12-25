// Package researchprovider defines the offline research tools.
package researchprovider

import (
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/research"
)

func Refine(name string, in *jsonschema.Schema) {
	if name == "get_research_quality" {
		in.Properties["quality_sha256"].Pattern = "^[0-9a-f]{64}$"
		in.Properties["period"].Pattern = research.QualityPeriodPattern
	}
	if name == "read_research_panel" || name == "get_research_coverage" {
		in.Properties["dataset_sha256"].Pattern = "^[0-9a-f]{64}$"
		if name == "read_research_panel" {
			in.Properties["table"].Enum = []any{"panel", "sensors", "links"}
			min := 0.0
			in.Properties["offset"].Minimum = &min
			in.Properties["month"].Pattern = "^[0-9]{4}-(0[1-9]|1[0-2])$"
		}
	}
}

func GetResearchQuality() module.Tool {
	return contracts.Contextual("get_research_quality", "Verify a pinned Barcelona quality report and return one period of city and district counts. CityBikes events, XEMA daily checks, port observations and model context remain separate.", research.Quality, Refine)
}

func GetResearchCoverage() module.Tool {
	return contracts.Contextual("get_research_coverage", "Verify all monthly research files and report city, sensor and area-hour coverage, missing publications, gap intervals and exclusions.", research.Coverage, Refine)
}

func ReadResearchPanel() module.Tool {
	return contracts.Contextual("read_research_panel", "Read an offline Barcelona measurement panel, individual sensor rows or spatial links by pinned dataset ID and month. Missing values are empty fields.", research.Read, Refine)
}

// Tools returns the explicit standalone allowlist.
func Tools() []module.Tool {
	return []module.Tool{
		GetResearchQuality(),
		GetResearchCoverage(),
		ReadResearchPanel(),
	}
}
