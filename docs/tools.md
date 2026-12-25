# CLI and MCP tools

For the universal distribution see [built-in table tools and optional modules](modules.md) and its [standalone schemas](../schemas/universal-v1.json). The [module directory](modules.md#add-a-provider) maps operations to executables. The [domain tool lists](modules.md#domain-providers) include module-specific spatial and weather evidence readers. This reference covers the full distribution.

The [default registry](../schemas/v1.json) has 45 offline tools. The [online registry](../schemas/online-v1.json) adds nine tools. Use the same JSON arguments with either transport. For a smaller list, choose a [profile](local-readiness.md). The [operator CLI](architecture.md) also handles ingestion, export and catalog maintenance.

## Discovery and evidence

| Tool | Example question |
|---|---|
| [`doctor`](local-readiness.md) | Which snapshots, dependencies, gaps and build fingerprints are present in this store? |
| [`list_cities`](catalonia.md) | Which municipalities are configured and which files are installed? |
| [`discover_sources`](packs.md) | Which reviewed releases can I install, and which are already here? |
| `search_datasets` | Which local editions match *soroll*, *ruido* or *noise*? |
| [`describe_dataset`](sources.md) | Which fields, caveats and tools apply to this snapshot? |
| [`plan_query`](planner.md) | Which local sources could answer a question about noise and bikes in April? |
| [`query_data`](sources.md) | How many records have each road state code? Which weather readings lack a quality flag? |
| [`diff_versions`](versions.md) | What changed between two publications, down to keyed rows? |
| `get_evidence` | Which files, filters and calculation produced this answer? |

## Portal access and acquisition

| Tool | Example question |
|---|---|
| [`list_portals`, `browse_portal`](portals.md) | Which portals can I search, and which datasets match my keywords? Requires `-online`. |
| [`describe_portal_dataset`, `query_portal`](portals.md) | Which fields can I select? How many records were published per year? Requires `-online`. |
| [`capture_portal`, `replay_portal`](portals.md) | Can I preserve a public query with its original responses and replay it offline? Capture requires `-online`. |
| [`search_portal`](packs.md) | Which Open Data BCN packages match a public keyword? Requires `-online`. |
| [`prepare_dataset`](packs.md) | Can I install a verified source or retain a publisher revision? Requires `-online`. |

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
| `get_coverage` | How many station-hours had a status update, and how many met the freshness rule? |
| [`get_weather_coverage`](power.md) | How many hours have both temperature and precipitation? How many are missing or dry? |
| `get_station_history` | Which coordinates and bike inventory were reported for a station by a given time? |
| [`join_sources`](joins.md) | When do traffic, noise and bike reports overlap in a district? Which air and weather stations near a school reported on the same dates? |
| `query_spatial` | Which noise levels and available bikes were reported within 500 m each hour? What weather data is available? |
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
