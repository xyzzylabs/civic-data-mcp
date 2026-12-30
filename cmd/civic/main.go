package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/xyzzylabs/civic-data-mcp/internal/archiveimage"
	"github.com/xyzzylabs/civic-data-mcp/internal/cadastre"
	"github.com/xyzzylabs/civic-data-mcp/internal/orthophoto"
	"github.com/xyzzylabs/civic-data-mcp/internal/permission"
	"github.com/xyzzylabs/civic-data-mcp/internal/sourcepack"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/barcelona/railbike"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/weather"
	"github.com/xyzzylabs/civic-data-mcp/internal/bundle"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/history"
	"github.com/xyzzylabs/civic-data-mcp/internal/packs"
	"github.com/xyzzylabs/civic-data-mcp/internal/portalcatalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/press"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
	"github.com/xyzzylabs/civic-data-mcp/internal/tabular"
	"github.com/xyzzylabs/civic-data-mcp/internal/workflow"
)

const usage = `Usage:
  civic -pack FILE -store DIR import_pack -key KEY -archive FILE
  civic version
  civic [-profile all|core|geo|transport|research] [-pack FILE] [-online] schemas
  civic -store DIR [-profile NAME] doctor < options.json
  civic -store DIR [-pack FILE] list_cities < empty-object.json
  civic -store DIR [-pack FILE] discover_sources < search.json
  civic -store DIR -online list_portals < empty-object.json
  civic -store DIR -online browse_portal < keywords.json
  civic -store DIR -online describe_portal_dataset < dataset.json
  civic -store DIR -online query_portal < request.json
  civic -store DIR -online capture_portal < request.json
  civic -store DIR -online search_orthophotos < area.json
  civic -store DIR -online capture_orthophoto < frame.json
  civic -store DIR compare_orthophotos < captures.json
  civic -store DIR -online capture_cadastre < municipality.json
  civic -store DIR read_cadastre < area.json
  civic -store DIR -online search_archive_images < request.json
  civic -store DIR -online capture_archive_image < request.json
  civic -store DIR read_archive_image < capture.json
  civic -store DIR find_source_alternatives < request.json
  civic -store DIR -online search_source_alternatives < request.json
  civic -store DIR find_missing_sources < needs.json
  civic -store DIR -online search_missing_sources < needs.json
  civic -store DIR build_source_package < selection.json
  civic -store DIR read_source_package < package.json
  civic -store DIR export_source_handoff -out NEW_DIR < package.json
  civic -store DIR -online search_events_online < request.json
  civic -store DIR import_orthophoto -archive FILE < manifest.json
  civic -store DIR import_cadastre -archive FILE < manifest.json
  civic -store DIR record_archive_permission -document FILE [-image JPEG] < decision.json
  civic -store DIR list_archive_permissions < filters.json
  civic -store DIR check_archive_permission < check.json
  civic -store DIR import_archive_image -archive FILE < manifest.json
  civic -store DIR import_newspaper -archive FILE < newspaper.json
  civic -store DIR -online capture_newspaper < page.json
  civic -store DIR -online search_ahcb < request.json
  civic -store DIR -online search_uab_press < request.json
  civic -store DIR -online fetch_uab_press -out NEW_DIR < selection.json
  civic -store DIR import_uab_press -archive DIR < batch.json
  civic -store DIR index_newspapers
  civic -store DIR search_timeline < request.json
  civic -store DIR search_newspapers < request.json
  civic -store DIR lookup_street_names < request.json
  civic -store DIR import_history_reference -archive FILE
  civic -store DIR search_history < request.json
  civic -store DIR list_archives
  civic -store DIR -online capture_archive < request.json
  civic -store DIR search_archive < request.json
  civic -store DIR inspect_sample < request.json
  civic -store DIR audit_resources < inventory-query.json
  civic -store DIR read_geopackage < layer-query.json
  civic -store DIR join_geopackages < layer-join.json
  civic -store DIR answer_panel < annual-query.json
  civic -store DIR -online acquire_resources < download-query.json
  civic -store DIR -online acquire_source < question.json
  civic -store DIR replay_portal < lookup.json
  civic -store DIR list_gtfs_schedules < empty-object.json
  civic -store DIR -online prepare_gtfs < source.json
  civic -store DIR import_gtfs -archive FILE < verified-source.json
  civic -store DIR read_gtfs_schedule < timetable.json
  civic -store DIR match_gtfs_rt < match.json
  civic -store DIR index_gtfs < match-ids.json
  civic -store DIR -online capture_gtfs < schedules.json
  civic -store DIR -online watch_gtfs -count 2 -interval 60s < schedules.json
  civic -store DIR get_gtfs_history < history.json
  civic -store DIR gtfs_route_reliability < route.json
  civic -store DIR [-context-store DIR] join_gtfs_context < context.json
  civic -store DIR prepare_research -inputs DIR (-manifest FILE | -index ID) -key FILE [-workers N]
  civic -store DIR read_mobility_flows < flows.json
  civic -store DIR read_traffic < traffic.json
  civic -store DIR read_mobility_gauges < gauges.json
  civic -store DIR get_research_coverage < dataset.json
  civic -store DIR get_research_quality < quality.json
  civic -store DIR read_research_panel < query.json
  civic -store DIR index_research -inputs DIR -manifest FILE [-workers N]
  civic -store DIR [-context-store DIR] export_replay -tool NAME -out NEW.zip < request.json
  civic -store NEW_DIR import_replay -archive FILE.zip -sha256 HEX
  civic -store DIR import_gbfs -information FILE -status FILE < pins.json
  civic -store DIR import_table -archive FILE < table-pin.json
  civic -store DIR [-online] expand_catalog -matrix-store DIR -out NEW_STORE [-samples DIR] < request.json
  civic -store NEW_STORE replay_catalog_expansion -matrix-store DIR < expansion.json
  civic -store NEW_STORE read_catalog_expansion < filters.json
  civic -store NEW_STORE assess_join_quality < joint-keys.json
  civic -store DIR verify_catalog -out MATRIX_STORE < sweep.json
  civic -store MATRIX_STORE read_catalog_matrix < filters.json
  civic -store DIR export_result -tool NAME -format csv|geojson|parquet -out NEW_FILE [-max-pages N] < request.json
  civic -store DIR export_parquet -out NEW.parquet < table.json
  civic -store DIR check_compatibility < pair.json
  civic -store DIR aggregate_table < grouping.json
  civic -store DIR export_join -out NEW_FILE.ndjson < join.json
  civic -store DIR search_portal_catalog < catalog-query.json
  civic -store DIR get_portal_history < history.json
  civic -store DIR plan_portal_join < plan.json
  civic -store DIR search_idescat < search.json
  civic -store DIR read_idescat < page.json
  civic -store DIR plan_idescat_join < plan.json
  civic -store DIR profile_portal < profile.json
  civic -store DIR join_portals < join.json
  civic -store DIR -online search_portal < keywords.json
  civic -store DIR [-pack FILE] -online prepare_dataset < source.json
  civic -store DIR resolve_place < place.json
  civic -store DIR plan_query | execute_plan | answer_query < request.json
  civic -store DIR search | list_categories | related_datasets | recommend_sources | preview_dataset < request.json
  civic -store DIR analyze_table | compare_groups | pivot_table | analyze_series < request.json
  civic -store DIR diff_versions < versions.json
  civic -store DIR get_geojson < map.json
  civic -store DIR export_evidence -out FILE < lookup.json
  civic -store NEW_DIR import_evidence -archive FILE
  civic xema-source YYYY-MM
  civic -store DIR import -manifest FILE -archive FILE [-month YYYY-MM] [-levels | -energy]
  civic -store DIR describe_dataset < snapshot.json
  civic -store DIR query_data < rows.json
  civic -store DIR compare_periods < comparison.json
  civic -store DIR join_sources < layers.json
  civic -store DIR query_spatial < area.json
  civic -store DIR search_datasets < search.json
  civic -store DIR get_station_history < history.json
  civic -store DIR get_coverage < question.json
  civic -store DIR get_weather_coverage < weather.json
  civic -store DIR get_evidence < lookup.json

Offline by default. Imports, captures, build_source_package, acquire_resources, acquire_source, index_gtfs, watch_gtfs and preparation commands can write to the store. Run civic schemas for JSON arguments.`

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help") {
		fmt.Println(usage)
		return
	}
	v, err := run(os.Args[1:], os.Stdin)
	if err != nil {
		var e *snapshot.Error
		if !errors.As(err, &e) {
			e = &snapshot.Error{Code: "invalid_request", Message: err.Error()}
		}
		_ = json.NewEncoder(os.Stderr).Encode(e)
		os.Exit(1)
	}
	if err = json.NewEncoder(os.Stdout).Encode(v); err != nil {
		os.Exit(1)
	}
}

func run(args []string, in io.Reader) (any, error) {
	f := flag.NewFlagSet("civic", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	store := f.String("store", "", "private local store")
	measurements := f.String("context-store", "", "optional read-only measurement store for join_gtfs_context")
	pack := f.String("pack", "", "operator source pack")
	profile := f.String("profile", "all", "all, core, geo, transport or research")
	online := f.Bool("online", false, "allow public catalogue search and local installation")
	if err := f.Parse(args); err != nil {
		return nil, err
	}
	if f.NArg() == 1 {
		switch f.Arg(0) {
		case "version":
			return service.BuildInfo(true), nil
		case "schemas":
			return service.Profile(*pack, *online, *measurements, *profile)
		}
	}
	// Describe an exact public export without performing an HTTP request.
	if f.NArg() == 2 && f.Arg(0) == "xema-source" {
		start, end, err := snapshot.Month(f.Arg(1), weather.Adapter.Zone)
		if err != nil {
			return nil, err
		}
		return snapshot.Pin{File: "xema-" + f.Arg(1) + ".json", URL: weather.URL(start, end), Catalogue: weather.Catalogue}, nil
	}
	if *store == "" || f.NArg() == 0 {
		return nil, errors.New("expected -store DIR and a command. Run civic help")
	}
	if f.Arg(0) == "expand_catalog" || f.Arg(0) == "replay_catalog_expansion" {
		if *pack != "" || *measurements != "" {
			return nil, errors.New("use portal stores only")
		}
		return expansionCommand(*store, *online, f.Args(), in)
	}
	if f.Arg(0) == "import_pack" {
		if *pack == "" || *online || *measurements != "" {
			return nil, errors.New("import_pack requires an offline -pack FILE")
		}
		opts := flag.NewFlagSet("import_pack", flag.ContinueOnError)
		opts.SetOutput(io.Discard)
		key := opts.String("key", "", "pack key")
		path := opts.String("archive", "", "archive file")
		if err := opts.Parse(f.Args()[1:]); err != nil || opts.NArg() != 0 || *key == "" || *path == "" {
			return nil, errors.New("expected import_pack -key KEY -archive FILE")
		}
		return packs.Import(*store, *pack, *key, *path)
	}
	if f.Arg(0) == "export_replay" || f.Arg(0) == "import_replay" {
		return replayCommand(*store, *measurements, *pack, *online, f.Args(), in)
	}
	if f.Arg(0) == "index_research" || f.Arg(0) == "prepare_research" {
		if *online || *pack != "" || *measurements != "" {
			return nil, errors.New("research preparation requires the offline store only")
		}
		return researchCommand(*store, f.Args())
	}
	if f.Arg(0) == "import_gbfs" && f.NArg() == 5 && f.Arg(1) == "-information" && f.Arg(3) == "-status" {
		var pins struct {
			Info   string `json:"information_sha256"`
			Status string `json:"status_sha256"`
		}
		b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
		if err != nil || len(b) > service.MaxRequest || json.Unmarshal(b, &pins) != nil {
			return nil, errors.New("expected information_sha256 and status_sha256")
		}
		return railbike.Import(*store, f.Arg(2), f.Arg(4), pins.Info, pins.Status)
	}
	if f.Arg(0) == "import_gtfs" && f.NArg() == 3 && f.Arg(1) == "-archive" {
		return rail.Import(*store, f.Arg(2), in)
	}
	if f.Arg(0) == "index_gtfs" && f.NArg() == 1 {
		var ids rail.IndexRequest
		b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
		if err != nil || len(b) > service.MaxRequest || json.Unmarshal(b, &ids) != nil {
			return nil, errors.New("expected schedule_id and capture_id")
		}
		return rail.Index(*store, ids)
	}
	if f.Arg(0) == "watch_gtfs" {
		if !*online || *pack != "" {
			return nil, errors.New("watch_gtfs requires -online and the built-in registry")
		}
		return watch(*store, f.Args()[1:], in)
	}
	switch f.Arg(0) {
	case "export_source_handoff":
		if *online || *pack != "" || *measurements != "" || f.NArg() != 3 || f.Arg(1) != "-out" || f.Arg(2) == "" {
			return nil, errors.New("use civic -store DIR export_source_handoff -out NEW_DIR offline with a package ID on stdin")
		}
		return sourcepack.ExportHandoff(context.Background(), *store, f.Arg(2), in)
	case "record_archive_permission":
		if *online || *pack != "" || *measurements != "" || f.NArg() != 3 && f.NArg() != 5 || f.Arg(1) != "-document" || f.Arg(2) == "" || f.NArg() == 5 && (f.Arg(3) != "-image" || f.Arg(4) == "") {
			return nil, errors.New("use civic -store DIR record_archive_permission -document FILE [-image JPEG] offline with a manifest on stdin")
		}
		return permission.Register(context.Background(), *store, f.Arg(2), f.Arg(4), in)
	case "import_cadastre", "import_orthophoto", "import_archive_image":
		if f.NArg() != 3 || f.Arg(1) != "-archive" || f.Arg(2) == "" || *online || *pack != "" || *measurements != "" {
			return nil, errors.New("use civic -store DIR " + f.Arg(0) + " -archive FILE offline with a manifest on stdin")
		}
		if f.Arg(0) == "import_cadastre" {
			return cadastre.Import(context.Background(), *store, f.Arg(2), in)
		}
		if f.Arg(0) == "import_archive_image" {
			return archiveimage.Import(context.Background(), *store, f.Arg(2), in)
		}
		return orthophoto.Import(context.Background(), *store, f.Arg(2), in)
	case "index_newspapers":
		if f.NArg() != 1 || *online || *pack != "" || *measurements != "" {
			return nil, errors.New("use civic -store DIR index_newspapers offline")
		}
		return press.BuildIndex(context.Background(), *store)
	case "fetch_uab_press":
		if f.NArg() != 3 || f.Arg(1) != "-out" || f.Arg(2) == "" || !*online || *pack != "" || *measurements != "" {
			return nil, errors.New("use civic -store DIR -online fetch_uab_press -out NEW_DIR with a selection on stdin")
		}
		return press.FetchUAB(context.Background(), f.Arg(2), in)
	case "import_uab_press":
		if f.NArg() != 3 || f.Arg(1) != "-archive" || f.Arg(2) == "" || *online || *pack != "" || *measurements != "" {
			return nil, errors.New("use civic -store DIR import_uab_press -archive DIR offline with a batch on stdin")
		}
		return press.ImportUAB(context.Background(), *store, f.Arg(2), in)
	}
	if f.Arg(0) == "import_newspaper" {
		if f.NArg() != 3 || f.Arg(1) != "-archive" || *online || *pack != "" || *measurements != "" {
			return nil, errors.New("use civic -store DIR import_newspaper -archive FILE offline with a manifest on stdin")
		}
		return press.Import(context.Background(), *store, f.Arg(2), in)
	}
	if f.Arg(0) == "import_history_reference" {
		if f.NArg() != 3 || f.Arg(1) != "-archive" || *online || *pack != "" || *measurements != "" {
			return nil, errors.New("use civic -store DIR import_history_reference -archive FILE offline")
		}
		return history.ImportReference(*store, f.Arg(2))
	}
	if f.Arg(0) == "import_table" && f.NArg() == 3 && f.Arg(1) == "-archive" {
		return portaljoin.ImportTable(*store, f.Arg(2), in)
	}
	if (f.Arg(0) == "export_parquet" || f.Arg(0) == "verify_catalog") && f.NArg() == 3 && f.Arg(1) == "-out" {
		if *online || *pack != "" || *measurements != "" {
			return nil, errors.New("use a local store only")
		}
		b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
		if err != nil || len(b) > service.MaxRequest || !tabular.UniqueJSON(b) {
			return nil, errors.New("expected a single small JSON object with unique fields")
		}
		d := json.NewDecoder(bytes.NewReader(b))
		d.DisallowUnknownFields()
		if f.Arg(0) == "verify_catalog" {
			var q portalcatalog.MatrixRequest
			if d.Decode(&q) != nil {
				return nil, errors.New("expected catalog_id and pair_radius_m")
			}
			return portalcatalog.VerifyCatalog(context.Background(), *store, f.Arg(2), q)
		}
		var q struct {
			ID string `json:"table_id"`
		}
		if d.Decode(&q) != nil {
			return nil, errors.New("expected a CSV table_id")
		}
		return portaljoin.ExportParquet(context.Background(), *store, q.ID, f.Arg(2))
	}
	if f.Arg(0) == "export_join" && f.NArg() == 3 && f.Arg(1) == "-out" {
		b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
		if err != nil {
			return nil, err
		}
		return service.ExportJoin(*store, f.Arg(2), b)
	}
	if f.Arg(0) == "import" {
		flags := flag.NewFlagSet("import", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		manifest := flags.String("manifest", "", "pin manifest")
		archive := flags.String("archive", "", "registered source file or archive")
		energy := flags.Bool("energy", false, "retain hourly LAeq for complete monitor-hours and minute extrema")
		levels := flags.Bool("levels", false, "retain minute LAeq extrema for spatial queries")
		month := flags.String("month", "", "YYYY-MM")
		if err := flags.Parse(f.Args()[1:]); err != nil {
			return nil, err
		}
		if flags.NArg() != 0 || *archive == "" || *manifest == "" {
			return nil, errors.New("usage: civic -store DIR import -manifest FILE -archive FILE [-month YYYY-MM]")
		}
		if *energy && *levels {
			return nil, errors.New("-energy already includes minute extrema. Select one profile")
		}
		profile := packs.Native(filepath.Base(*archive), *energy, *levels)
		if *pack != "" {
			p, err := packs.Load(*pack)
			if err != nil {
				return nil, err
			}
			matches := 0
			for _, s := range p.Sources {
				if s.Input.File == filepath.Base(*archive) && s.Month == *month {
					matches++
					profile = s.Adapter()
					describe := profile.Describe
					profile.Describe = func(pin snapshot.Pin, t time.Time) (snapshot.Manifest, error) {
						if pin != s.Input {
							return snapshot.Manifest{}, &snapshot.Error{Code: "invalid_manifest", Message: "operator pins differ from the pack"}
						}
						return describe(pin, t)
					}
				}
			}
			if matches != 1 || *energy || *levels {
				return nil, errors.New("use a unique pack edition, without profile flags")
			}
		}
		return snapshot.Import(*store, *manifest, *archive, *month, profile)
	}
	if f.Arg(0) == "import_evidence" && f.NArg() == 3 && f.Arg(1) == "-archive" {
		return bundle.Restore(*store, f.Arg(2))
	}
	if f.Arg(0) == "export_evidence" && f.NArg() == 3 && f.Arg(1) == "-out" {
		var q struct {
			ID string `json:"evidence_id"`
		}
		b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
		if err != nil || len(b) > service.MaxRequest || json.Unmarshal(b, &q) != nil || q.ID == "" || len(q.ID) > 2048 {
			return nil, errors.New("expected evidence_id")
		}
		return bundle.Export(*store, q.ID, f.Arg(2))
	}
	tools, err := service.Profile(*pack, *online, *measurements, *profile)
	if err != nil {
		return nil, err
	}
	if f.Arg(0) == "export_result" {
		if *online {
			return nil, errors.New("export_result requires offline mode")
		}
		return workflow.ExportResult(context.Background(), *store, tools, f.Args()[1:], in)
	}
	// CLI users may opt into this local write without enabling network tools.
	if !*online && *pack == "" && f.Arg(0) == "build_source_package" {
		tools = append(tools, sourcepack.Writer())
	}
	for _, t := range tools {
		if f.NArg() == 1 && f.Arg(0) == t.Name {
			b, err := io.ReadAll(io.LimitReader(in, service.MaxRequest+1))
			if err != nil {
				return nil, fmt.Errorf("read arguments: %w", err)
			}
			return t.Run(*store, b)
		}
	}
	return nil, errors.New("unknown command or extra arguments")
}
