# CLI and MCP tools

The CLI and MCP server accept the same JSON arguments for each shared tool. Run `civic schemas` with the same profile or module flags as your server, or inspect the client's `tools/list` response.

| Configuration | Tools | Reference |
| --- | ---: | --- |
| Universal, bare host | 3 | [Inventory, reading and aggregation](../schemas/universal-v1.json) |
| Universal, all 20 providers | 93 | [Tools by provider](modules.md#add-a-provider) and [domain readers](modules.md#domain-providers) |
| Full, default offline | 89 | [Offline schemas](../schemas/v1.json) and [smaller profiles](local-readiness.md#start-with-a-small-tool-list) |
| Full, online | 113 | [Online schemas](../schemas/online-v1.json) and [store writes](clients.md#enable-public-requests) |

The two full counts use the built-in catalog and `all` profile. A custom acquisition pack narrows the online list. The universal host runs offline even when every provider is enabled. Its six extra names are `list_modules`, `read_table`, `list_catalonia_municipalities`, `get_observation_evidence`, `get_spatial_evidence` and `get_weather_evidence`.

The sections below cover the full distribution. Local file imports, exports and catalog maintenance are [operator CLI commands](architecture.md).

Both distributions offer [resources, prompts, charts and maps](mcp-apps.md). Use [`export_result`](workflows.md#export-rows-locally) in the CLI for CSV, GeoJSON and Parquet files.

## Discovery and evidence

| Tool | Example question |
|---|---|
| [`list_directories`, `discover_apis`](sourcedir.md) | Which APIs and dataset identifiers are present in this edition? Which access details changed? |
| [`semantic_catalog`, `audit_equivalence`](semantics.md) | Which [methods](method-extraction.md) do publishers describe? Do the [values](sample-comparison.md) agree on shared keys? |
| [`inspect_sample`](inspect-sample.md) | Which dimensions, geometries, intervals and missing values occur in a [sampled source](source-structures.md)? |
| [`list_archives`, `search_archive`](archives.md) | Which metadata readers and [reference-only sources](archives.md#reference-only-sources) can I use? Which saved works and collections match a subject or year? |
| [`search_events_online`](events.md) | Which reviewed links match an event, and which publisher descriptions can I verify now? |
| [`find_missing_sources`, `search_missing_sources`](source-packages.md) | Which visual subjects have a verified local image, and which archives have alternatives? |
| [`find_source_alternatives`, `search_source_alternatives`](source-packages.md#find-alternatives) | Which other works could replace an image excluded during rights review? |
| [`list_archive_permissions`, `check_archive_permission`](archive-permissions.md) | What did the archive authorize for my project? Does the current grant cover this use and allow a local copy? |
| [`build_source_package`, `read_source_package`](source-packages.md#build-and-verify) | Can I collect the selected JPEGs with credits, rights evidence and a list of unresolved entries? |
| [`search_archive_images`, `capture_archive_image`, `read_archive_image`](archive-images.md) | Which records describe a scene? Can I save a permitted still with the original credit? |
| [`search_orthophotos`, `capture_orthophoto`, `compare_orthophotos`](orthophotos.md) | Which epochs cover the same area and how do the rendered frames differ? |
| [`capture_cadastre`, `read_cadastre`](cadastre.md) | Which building polygons intersect an area? Which parts have floor counts or recorded dates? |
| [`search_timeline`](timeline.md) | Which newspaper pages, archival descriptions and open data mention the same place or organization across years? |
| [`search_history`](historical-search.md) | Which descriptions mention a period, street, municipality or institution? Which present-day records match? |
| [`lookup_street_names`](historical-search.md#street-name-dates) | What was the documented period for a former street name? |
| [`search_ahcb`](catalan-press.md#search-the-barcelona-city-archive) | Which issues does the city archive match by content? Requires `-online`. |
| [`search_uab_press`](catalan-press.md#find-dated-issues-at-uab) | Which issue dates and PDF digests does UAB publish? Requires `-online`. |
| [`search_newspapers`](newspapers.md) | Which saved pages contain a phrase, a possible OCR variant or a former street name? |
| [`capture_newspaper`](newspapers.md) | Can I save one OCR page from Historic Oregon Newspapers? Requires `-online` and the built-in catalog. |
| [`capture_archive`](archives.md) | Can I save a collection page or an individual record? Requires `-online` and the built-in catalog. |
| [`audit_resources`](resources.md) | Do the publisher and the catalogue list the same files? What did the saved samples cover? |
| [`read_geopackage`, `join_geopackages`](resources.md#read-and-join-geopackage-samples) | Which attributes and geometries were sampled, and which pairs match? |
| [`answer_panel`](resources.md#read-an-answer) | Which annual counts can I verify across files and what is missing? |
| [`acquire_resources`](resources.md#approved-downloads) | Can approved publisher files fill the gaps? Requires `-online` and the built-in catalog. |
| [`find_source`](find-source.md) | Which saved sources match my question? Is there enough evidence to choose one? |
| [`acquire_source`](acquire-source.md) | Can I fetch missing samples, verify them and check the choice again? Requires `-online` and the built-in catalog. |
| [`select_source`](source-selection.md) | Which source has the most recent usable coverage? How do data quality and provenance affect that choice? |
| [`source_history`](source-history.md) | Which editions were saved, and which observed values changed between them? |
| [`list_indicators`, `match_indicators`](indicators.md) | Which sources share units and methodology? Which cross-publisher matches need review? |
| [`search`, `list_categories`](explore.md) | Which datasets and [saved archive descriptions](explore.md#search-data-and-archives-together) match a query? Which data categories are available? |
| [`recommend_sources`, `related_datasets`](explore.md) | Which sources match my question and which saved samples overlap? |
| [`preview_dataset`](explore.md) | Which fields and sample rows can I inspect before choosing a reader? |
| [`answer_query`, `execute_plan`](workflows.md) | What does the local evidence show, and can I review the plan first? |
| [`doctor`](local-readiness.md) | Which snapshots, dependencies, gaps and build fingerprints are present in this store? |
| [`list_cities`](catalonia.md) | Which municipalities are configured and which files are installed? |
| [`discover_sources`](packs.md) | Which reviewed releases can I install, and which are already here? |
| [`search_datasets`](search.md) | Which local editions match *soroll*, *ruido* or *noise*? |
| [`describe_dataset`](sources.md) | Which fields, caveats and tools apply to this snapshot? |
| [`plan_query`](planner.md) | Which local sources could answer a question about noise and bikes in April? |
| [`query_data`](sources.md) | How many records have each road state code? Which weather readings lack a quality flag? |
| [`diff_versions`](versions.md) | What changed between two publications, down to keyed rows? |
| [`get_evidence`](versions.md) | Which files, filters and calculation produced this answer? |

## Portal access and acquisition

| Tool | Example question |
|---|---|
| [`list_portals`, `browse_portal`](portals.md) | Which portals can I search, and which datasets match my keywords? Requires `-online`. |
| [`describe_portal_dataset`, `query_portal`](portals.md) | Which fields can I select? How many records were published per year? Requires `-online`. |
| [`capture_portal`, `replay_portal`](portals.md) | Can I preserve a public query with its original responses and replay it offline? Capture requires `-online`. |
| [`search_portal`](packs.md) | Which Open Data BCN packages match a public keyword? Requires `-online`. |
| [`prepare_dataset`](packs.md) | Can I install a verified source or retain a publisher revision? Requires `-online`. |

## Descriptive analysis

| Tool | Example question |
|---|---|
| [`compare_territories`](indicators.md) | What can I compare for the same indicator on common periods? |
| [`find_factors`](factors.md) | Which other measures changed at the same time or earlier? |
| [`route_transit`, `transit_isochrone`, `analyze_accessibility`](transportnet.md) | Where can I go within a time budget on a saved timetable? |
| [`analyze_table`](analytics.md#distributions-and-correlations) | How does the distribution vary by territory? |
| [`pivot_table`](analytics.md#pivots-and-measures) | What share of each group belongs to each category? |
| [`compare_groups`](analytics.md) | How did the same measure change between regions or periods? |
| [`analyze_series`](analytics.md#trends-seasons-and-gaps) | Which periods have gaps, a trend or unusual values? |

## Catalogs and joins

| Tool | Example question |
|---|---|
| [`search_portal_catalog`](portal-directory.md) | Which datasets have saved rows? Which have usable time, municipality, point or polygon keys? Can I find partners for a saved page? |
| [`read_catalog_matrix`](scaling.md#verify-a-whole-catalog) | Which pairs produced matches on their captured pages, and which require review? |
| [`read_catalog_expansion`](catalog-expansion.md) | Which previously matched pairs still overlap on larger samples? Which queries are complete? |
| [`get_portal_history`](historical-coverage.md) | Which periods, municipalities and Barcelona districts appear across captured pages and releases? |
| [`plan_portal_join`](expanded-coverage.md) | Which municipality and uninterrupted period have verified row matches in two larger local samples? |
| [`profile_portal`, `join_portals`](portal-joins.md) | Which rows match by time, distance, polygon, municipality or common keys in files and portal pages? |
| [`aggregate_table`](table-analytics.md#count-or-summarize) | How many rows and valid measurements are there per group across CSV or Parquet partitions? |
| [`check_compatibility`](table-analytics.md#check-before-joining) | Do the selected sources actually overlap, and which rows would repeat? |
| [`assess_join_quality`](join-quality.md) | Are the inputs complete, are dates usable and do the sources share evidence? |

## Regional data and measurements

| Tool | Example question |
|---|---|
| [`search_idescat`, `read_idescat`](idescat.md) | Which Idescat tables are saved locally, and what are the values, units and status flags beyond the first page? |
| [`plan_idescat_join`](idescat.md) | Which non-null cells share a calendar year, a published area or both? |
| [`resolve_place`](places.md) | Where is Passeig de Gràcia 43? Is the address ambiguous? |
| [`get_geojson`](places.md) | Can I map the stations around this building at noon? |
| [`get_coverage`](bicing.md#count-hours) | How many station-hours had a status update, and how many met the freshness rule? |
| [`get_weather_coverage`](power.md) | How many hours have both temperature and precipitation? How many are missing or dry? |
| [`get_station_history`](bicing.md) | Which coordinates and bike inventory were reported for a station by a given time? |
| [`join_sources`](joins.md) | When do traffic, noise and bike reports overlap in a district? Which air and weather stations near a school reported on the same dates? |
| [`query_spatial`](spatial.md) | Which noise levels and available bikes were reported within 500 m each hour? What weather data is available? |
| [`compare_periods`](comparison.md) | How do bikes per station, empty stations and noise differ between wet and dry hours in the same area? |

[Barcelona mobility inputs](mobility.md) have a separate April 2024 offline check with import instructions, source pins and limitations.

[Noise](barcelona.md) uses
minute levels. [Bicing](bicing.md) uses independent status and station
information archives. [Spatial queries](spatial.md) join reports by position and elapsed hour, with optional daily or hourly weather. [Search](search.md) recognizes tested English,
Spanish, Catalan and Russian aliases. An occupied hour can include just one sample.
Station inventories cannot establish how many trips occurred.

The [Barcelona catalogue](search.md) includes 38 native datasets and feeds across transport,
air, energy, weather, noise, geography, public services, culture and calendars.
[Native tables](sources.md) support filtering, column selection and counts.
[Source joins](joins.md) align measurements by time and filter points or
road segments by radius or district. Annual and monthly totals retain their
native resolution. Use `describe_dataset` to check the available tools.

## Mobility and rail

| Tool | Example question |
|---|---|
| [`read_mobility_flows`](mitms-flows.md) | Which Barcelona district pairs have published trips at a given departure hour? What is the sum of reported weights for 1 April 2024? |
| [`read_traffic`](barcelona-traffic.md) | Which hours have current road states or travel times? Is a segment line available? |
| [`read_mobility_gauges`](barcelona-gauges.md) | Which counters are nearby and which month and day-type indicators are available? |
| [`list_gtfs_rt`, `read_gtfs_rt`](gtfs-rt.md) | Which FGC and Renfe feeds can I capture? Can I inspect vehicle positions, stop updates and alerts from one saved instant? |
| [`list_gtfs_schedules`, `prepare_gtfs`, `read_gtfs_schedule`](gtfs-rail.md) | Which trains are scheduled to stop at a station on a particular service day? Preparation requires `-online`. |
| [`match_gtfs_rt`, `capture_gtfs`, `get_gtfs_history`](gtfs-rail.md) | How did the published arrival forecast change relative to the timetable? Does the reported delay agree? Capture requires `-online`. |
| [`gtfs_route_reliability`](gtfs-context.md) | How many distinct stop forecasts fall within a tolerance of the timetable? How many trips and cancellations were reported? |
| [`join_gtfs_context`](gtfs-context.md) | What weather, noise and Bicing observations are available near a train position, forecast, planned stop or station site in the Barcelona area? |

## Research Edition

| Tool | Example question |
|---|---|
| [`get_research_quality`](research-p1.md) | How much primary, supplementary and weather support does each district have for a selected period? |
| [`get_research_coverage`, `read_research_panel`](research.md) | Which area-hours have usable data from both networks? Can I inspect individual sensors and spatial links? |
