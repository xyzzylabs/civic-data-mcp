package indicators

import (
	"context"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
)

type territoryIndex = portaljoin.Territories

func loadTerritoryIndex(ctx context.Context, root string, ids []string) (*territoryIndex, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > 16 {
		return nil, invalid("expected at most 16 municipal boundary tables")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !snapshot.DigestPattern.MatchString(id) || seen[id] {
			return nil, invalid("territory_table_ids must be distinct lowercase SHA-256 IDs")
		}
		seen[id] = true
	}
	return portaljoin.LoadTerritories(ctx, root, ids)
}

// Restrict language aliases to complete administrative terms. In particular
// "city", "municipal district" and an unqualified "area" remain separate.
func territoryLevel(s string) string {
	switch strings.ToLower(s) {
	case "municipality", "municipi", "municipio", "commune":
		return "municipality"
	case "comarca":
		return "comarca"
	case "province", "provincia", "província":
		return "province"
	case "region", "regió", "región", "région":
		return "region"
	case "district", "districte", "distrito":
		return "district"
	case "neighbourhood", "neighborhood", "barri", "barrio":
		return "neighbourhood"
	case "country", "país", "pays":
		return "country"
	default:
		return s
	}
}

// Reviewed tables use exact keys by default. Supplying a boundary edition
// explicitly selects its municipality code system. Never reinterpret names,
// add missing zeroes or accept obsolete codes by dropping the final digit.
func territoryKey(index *territoryIndex, level, raw string) (string, error) {
	if index == nil {
		return raw, nil
	}
	if territoryLevel(level) != "municipality" {
		return "", invalid("municipal boundary tables require municipality-level keys")
	}
	code, ok := index.CanonicalMunicipality(raw)
	if !ok {
		return "", invalid("municipality code outside the selected boundary edition")
	}
	return code, nil
}
