package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

// SourceDigest can identify an exported tree built without Git metadata.
// Pass -ldflags '-X github.com/xyzzylabs/civic-data-mcp/internal/service.SourceDigest=...'.
var SourceDigest string

type Build struct {
	Version  string `json:"version"`
	Go       string `json:"go"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Revision string `json:"revision,omitempty"`
	Modified string `json:"modified,omitempty"`
	Source   string `json:"source_sha256,omitempty"`
	Binary   string `json:"executable_sha256,omitempty"`
}

func BuildInfo(binary bool) Build {
	b := Build{Version: Version, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if snapshot.DigestPattern.MatchString(SourceDigest) {
		b.Source = SourceDigest
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				b.Revision = s.Value
			case "vcs.modified":
				b.Modified = s.Value
			}
		}
	}
	if binary {
		if path, err := os.Executable(); err == nil {
			if f, err := os.Open(path); err == nil {
				defer f.Close()
				h := sha256.New()
				if _, err = io.Copy(h, f); err == nil {
					b.Binary = hex.EncodeToString(h.Sum(nil))
				}
			}
		}
	}
	return b
}

var profileTools = map[string]string{
	"core":      "get_coverage get_evidence search_datasets describe_dataset query_data list_cities discover_sources plan_query doctor read_catalog_matrix search_portal_catalog list_portals browse_portal describe_portal_dataset query_portal search_portal prepare_dataset",
	"geo":       "get_weather_coverage compare_periods query_spatial get_station_history join_sources resolve_place get_geojson diff_versions replay_portal search_idescat read_idescat plan_idescat_join get_portal_history plan_portal_join profile_portal join_portals aggregate_table check_compatibility capture_portal",
	"transport": "read_traffic read_mobility_flows read_mobility_gauges list_gtfs_schedules read_gtfs_schedule match_gtfs_rt gtfs_route_reliability join_gtfs_context get_gtfs_history list_gtfs_rt read_gtfs_rt prepare_gtfs capture_gtfs",
	"research":  "get_research_quality get_research_coverage read_research_panel aggregate_table check_compatibility join_portals profile_portal compare_periods query_spatial get_weather_coverage get_station_history join_sources diff_versions",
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

	list = append(list, contextual("doctor", "Inspect the configured local snapshot store, missing dependencies and readiness. Optional verify rechecks one bounded page of source bytes. Never downloads data.", info.inspect))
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
