// Package weatherprovider defines the offline weather tools.
package weatherprovider

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/contracts"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
	"github.com/xyzzylabs/civic-data-mcp/internal/weatherquery"
)

func GetWeatherCoverage() module.Tool {
	return contracts.Tool("get_weather_coverage", "Count temperature, precipitation and complete hours per weather series. Distinguish model estimates (NASA POWER) from station observations and missing precipitation from numeric zero.", weatherquery.GetWeatherCoverage)
}

// Tools returns the explicit standalone allowlist.
func Tools() []module.Tool {
	return []module.Tool{
		GetWeatherCoverage(),
		contracts.Tool("get_weather_evidence", "Verify and reconstruct a wx1 weather coverage receipt in this store.", weatherquery.GetEvidence),
	}
}
