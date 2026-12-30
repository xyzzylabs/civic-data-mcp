package service

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/providers/diagnostics"
	"github.com/xyzzylabs/civic-data-mcp/internal/version"
	"github.com/xyzzylabs/civic-data-mcp/internal/workflow"
)

// SourceDigest can identify an exported tree built without Git metadata.
// Pass -ldflags '-X github.com/xyzzylabs/civic-data-mcp/internal/service.SourceDigest=...'.
var SourceDigest string

type Build = version.Build

func BuildInfo(binary bool) Build { return version.BuildInfo(binary, SourceDigest) }

var profileTools = map[string]string{
	"core":      "list_archives search_archive search_history search_timeline search_archive_images capture_archive_image read_archive_image find_missing_sources find_source_alternatives search_missing_sources search_source_alternatives build_source_package read_source_package list_archive_permissions check_archive_permission search_events_online search_newspapers lookup_street_names capture_newspaper search_ahcb search_uab_press capture_archive inspect_sample semantic_catalog audit_equivalence find_source acquire_source select_source source_history list_indicators match_indicators list_directories discover_apis audit_resources answer_panel acquire_resources search list_categories recommend_sources get_coverage get_evidence search_datasets describe_dataset query_data list_cities discover_sources plan_query doctor read_catalog_matrix search_portal_catalog list_portals browse_portal describe_portal_dataset query_portal search_portal prepare_dataset",
	"geo":       "read_geopackage join_geopackages compare_orthophotos search_orthophotos capture_orthophoto read_cadastre capture_cadastre compare_territories find_factors related_datasets preview_dataset analyze_table pivot_table analyze_series compare_groups route_transit transit_isochrone analyze_accessibility get_weather_coverage compare_periods query_spatial get_station_history join_sources resolve_place get_geojson diff_versions replay_portal search_idescat read_idescat plan_idescat_join get_portal_history plan_portal_join profile_portal join_portals aggregate_table check_compatibility read_catalog_expansion assess_join_quality capture_portal",
	"transport": "route_transit transit_isochrone analyze_accessibility read_traffic read_mobility_flows read_mobility_gauges list_gtfs_schedules read_gtfs_schedule match_gtfs_rt gtfs_route_reliability join_gtfs_context get_gtfs_history list_gtfs_rt read_gtfs_rt prepare_gtfs capture_gtfs",
	"research":  "read_geopackage join_geopackages compare_orthophotos search_orthophotos capture_orthophoto read_cadastre capture_cadastre compare_territories find_factors related_datasets preview_dataset analyze_table pivot_table analyze_series compare_groups get_research_quality get_research_coverage read_research_panel aggregate_table check_compatibility read_catalog_expansion assess_join_quality join_portals profile_portal compare_periods query_spatial get_weather_coverage get_station_history join_sources diff_versions",
}

// Profile restricts the advertised and callable query tools. It cannot grant online access.
func Profile(path string, online bool, measurements, name string) ([]Tool, error) {
	if name == "" {
		name = "all"
	}
	if _, ok := profileTools[name]; name != "all" && !ok {
		return nil, fmt.Errorf("expected profile all, core, geo, transport or research")
	}
	info := configuration{Profile: name, Online: online, Build: BuildInfo(false)}
	list, err := registry(&info, path, online, measurements)
	if err != nil {
		return nil, err
	}
	names := strings.Fields(profileTools["core"] + " " + profileTools[name])
	list = slices.DeleteFunc(list, func(t Tool) bool { return name != "all" && !slices.Contains(names, t.Name) })

	list = append(list, workflow.Tools(list)...)
	list = append(list, diagnosticsprovider.Doctor(&info))
	for _, t := range list {
		info.Tools = append(info.Tools, t.Name)
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	info.SchemaSHA256 = snapshot.Hash(raw)
	return list, nil
}
