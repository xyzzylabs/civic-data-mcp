package catalog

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
	out := make(map[string][]string, len(datasets))
	for _, d := range datasets {
		out[d.id] = append([]string{d.id, d.name, d.title}, aliases[language][d.id]...)
	}
	return out
}
