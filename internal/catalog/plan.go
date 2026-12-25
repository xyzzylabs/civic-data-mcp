package catalog

import (
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Reference identifiers used by the local query planner.
const (
	DistrictsID       = districtsID
	RoadGeometryID    = roadGeometryID
	GaugeSitesID      = gaugeSitesID
	WeatherStationsID = weatherStationsID
)

// Normalize uses the same token boundaries and accent handling as Search.
func Normalize(s string) string { return normalize(s) }

// PlanningAliases returns an independent copy. Dataset IDs, names and
// original titles are valid in every language, as in Search.
func PlanningAliases(language string) map[string][]string {
	datasets := configured()
	out := make(map[string][]string, len(datasets))
	for _, d := range datasets {
		out[d.ID] = append([]string{d.ID, d.Name, d.Title}, d.Aliases[language]...)
	}
	return out
}

// ProfileTerms merges frozen pack aliases with the municipal vocabulary.
// It never mutates a snapshot or interprets arbitrary field names as aliases.
func ProfileTerms(id string, profile *snapshot.Profile, lang string) []string {
	var terms []string
	for _, l := range []string{"en", "es", "ca", "ru"} {
		if lang != "" && lang != l {
			continue
		}
		terms = append(terms, profile.Aliases[l]...)
		if l == "ru" {
			switch strings.TrimPrefix(id, "pack:"+profile.City+":") {
			case "schools":
				terms = append(terms, "школы", "школ", "учебные заведения", "образовательные учреждения")
			case "xema-stations":
				terms = append(terms, "метеостанции", "метеостанций", "станции XEMA")
			case "xema":
				terms = append(terms, "погода", "погоды", "XEMA")
			case "air":
				terms = append(terms, "качество воздуха", "качества воздуха")
			}
		}
		if profile.Power != nil {
			switch l {
			case "en":
				terms = append(terms, "weather NASA POWER", "NASA POWER weather", "NASA POWER weather reanalysis")
			case "es":
				terms = append(terms, "tiempo NASA POWER", "meteorología NASA POWER")
			case "ca":
				terms = append(terms, "temps NASA POWER", "meteorologia NASA POWER")
			case "ru":
				terms = append(terms, "NASA POWER", "POWER", "MERRA-2", "погода NASA", "погода NASA POWER", "реанализ NASA")
			}
		}
	}
	return terms
}
