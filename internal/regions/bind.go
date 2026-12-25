package regions

import (
	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/regionpins"
)

// Bind selects the municipal mappings for this offline provider process.
// Other configured sources are still available for discovery.
func Bind(lib []Pack) error {
	aliases, err := cityAliases(lib)
	if err != nil {
		return err
	}
	var entries []regionpins.Release
	var metadata []catalog.Dataset
	for _, p := range lib {
		metadata = append(metadata, p.Catalog...)
		for _, s := range p.Sources {
			if s.Profile != nil {
				entries = append(entries, regionpins.Release{DatasetID: s.DatasetID, Publisher: s.Publisher, Month: s.Month, Input: s.Input, Profile: s.Profile})
			}
		}
	}
	if err := catalog.Install(metadata, aliases); err != nil {
		return err
	}
	return regionpins.Install(entries)
}
