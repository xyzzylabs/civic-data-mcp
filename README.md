# Civic Data MCP

Explore local public data and check how much of a time window is covered by published measurements.
The Go CLI and MCP stdio server share one query engine. Both work offline by default.
Use the optional online mode to explore [17 public data portals](docs/portals.md), save a reproducible page or install a reviewed release.
Export a measurement or comparison with its inputs for offline verification.
[Research Edition](docs/research.md) builds a two-year Barcelona panel, including empty cells, gaps and quality masks. [Query replay](docs/replay.md) verifies portable join evidence in a clean store.

[Version 0.30.0](docs/scaling.md) streams spatial and temporal joins, reads flat Parquet tables and verifies join candidates across an entire saved catalog. Build with cached dependencies using `bash scripts/build_local.sh bin/0.30.0`. See [profiles and diagnostics](docs/local-readiness.md) and [declarative CSV, JSON and GeoJSON imports](docs/packs.md#add-a-local-table-without-go).

| Tool | Example question |
|---|---|
| [`aggregate_table`](docs/table-analytics.md#count-or-summarize) | How many rows and valid measurements are there per group across CSV or Parquet partitions? |
| [`read_catalog_matrix`](docs/scaling.md#verify-a-whole-catalog) | Which pairs produced matches on their captured pages, and which require review? |
| [`check_compatibility`](docs/table-analytics.md#check-before-joining) | Do the selected sources actually overlap, and which rows would repeat? |
| [`doctor`](docs/local-readiness.md) | Which snapshots, dependencies, gaps and build fingerprints are present in this store? |
| [`read_mobility_flows`](docs/mitms-flows.md) | Which Barcelona district pairs have published trips at a given departure hour? What is the sum of reported weights for 1 April 2024? |
| [`read_traffic`](docs/barcelona-traffic.md) | Which hours have current road states or travel times? Is a segment line available? |
| [`read_mobility_gauges`](docs/barcelona-gauges.md) | Which counters are nearby and which month and day-type indicators are available? |
| [`get_research_quality`](docs/research-p1.md) | How much primary, supplementary and weather support does each district have for a selected period? |
| [`get_research_coverage`, `read_research_panel`](docs/research.md) | Which area-hours have usable data from both networks? Can I inspect individual sensors and spatial links? |
| [`list_cities`](docs/catalonia.md) | Which municipalities are configured and which files are installed? |
| [`discover_sources`](docs/packs.md) | Which reviewed releases can I install, and which are already here? |
| [`list_portals`, `browse_portal`](docs/portals.md) | Which portals can I search, and which datasets match my keywords? Requires `-online`. |
| [`describe_portal_dataset`, `query_portal`](docs/portals.md) | Which fields can I select? How many records were published per year? Requires `-online`. |
| [`capture_portal`, `replay_portal`](docs/portals.md) | Can I preserve a public query with its original responses and replay it offline? Capture requires `-online`. |
| [`list_gtfs_rt`, `read_gtfs_rt`](docs/gtfs-rt.md) | Which FGC and Renfe feeds can I capture? Can I inspect vehicle positions, stop updates and alerts from one saved instant? |
| [`list_gtfs_schedules`, `prepare_gtfs`, `read_gtfs_schedule`](docs/gtfs-rail.md) | Which trains are scheduled to stop at a station on a particular service day? Preparation requires `-online`. |
| [`match_gtfs_rt`, `capture_gtfs`, `get_gtfs_history`](docs/gtfs-rail.md) | How did the published arrival forecast change relative to the timetable? Does the reported delay agree? Capture requires `-online`. |
| [`gtfs_route_reliability`](docs/gtfs-context.md) | How many distinct stop forecasts fall within a tolerance of the timetable? How many trips and cancellations were reported? |
| [`join_gtfs_context`](docs/gtfs-context.md) | What weather, noise and Bicing observations are available near a train position, forecast, planned stop or station site in the Barcelona area? |
| [`search_portal_catalog`](docs/portal-directory.md) | Which datasets have saved rows? Which have usable time, municipality, point or polygon keys? Can I find partners for a saved page? |
| [`search_idescat`, `read_idescat`](docs/idescat.md) | Which Idescat tables are saved locally, and what are the values, units and status flags beyond the first page? |
| [`plan_idescat_join`](docs/idescat.md) | Which non-null cells share a calendar year, a published area or both? |
| [`get_portal_history`](docs/historical-coverage.md) | Which periods, municipalities and Barcelona districts appear across captured pages and releases? |
| [`plan_portal_join`](docs/expanded-coverage.md) | Which municipality and uninterrupted period have verified row matches in two larger local samples? |
| [`profile_portal`, `join_portals`](docs/portal-joins.md) | Which rows match by time, distance, polygon, municipality or common keys in files and portal pages? |
| [`search_portal`](docs/packs.md) | Which Open Data BCN packages match a public keyword? Requires `-online`. |
| [`prepare_dataset`](docs/packs.md) | Can I install a verified source or retain a publisher revision? Requires `-online`. |
| [`resolve_place`](docs/places.md) | Where is Passeig de Gràcia 43? Is the address ambiguous? |
| [`plan_query`](docs/planner.md) | Which local sources could answer a question about noise and bikes in April? |
| [`get_geojson`](docs/places.md) | Can I map the stations around this building at noon? |
| [`diff_versions`](docs/versions.md) | What changed between two publications, down to keyed rows? |
| `search_datasets` | Which local editions match *soroll*, *ruido* or *noise*? |
| [`describe_dataset`](docs/sources.md) | Which fields, caveats and tools apply to this snapshot? |
| [`query_data`](docs/sources.md) | How many records have each road state code? Which weather readings lack a quality flag? |
| `get_coverage` | How many station-hours had a status update, and how many met the freshness rule? |
| [`get_weather_coverage`](docs/power.md) | How many hours have both temperature and precipitation? How many are missing or dry? |
| `get_station_history` | Which coordinates and bike inventory were reported for a station by a given time? |
| [`join_sources`](docs/joins.md) | When do traffic, noise and bike reports overlap in a district? Which air and weather stations near a school reported on the same dates? |
| `query_spatial` | Which noise levels and available bikes were reported within 500 m each hour? What weather data is available? |
| [`compare_periods`](docs/comparison.md) | How do bikes per station, empty stations and noise differ between wet and dry hours in the same area? |
| `get_evidence` | Which files, filters and calculation produced this answer? |

[Barcelona mobility inputs](docs/mobility.md) have a separate April 2024 offline check with import instructions, source pins and limitations.

[Noise](docs/barcelona.md) uses
minute levels. [Bicing](docs/bicing.md) uses independent status and station
information archives. [Spatial queries](docs/spatial.md) join reports by position and elapsed hour, with optional daily or hourly weather. [Search](docs/search.md) recognizes tested English,
Spanish, Catalan and Russian aliases. An occupied hour can include just one sample.
Station inventories cannot establish how many trips occurred.

The [Barcelona catalogue](docs/search.md) includes 38 native datasets and feeds across transport,
air, energy, weather, noise, geography, public services, culture and calendars.
[Native tables](docs/sources.md) support filtering, column selection and counts.
[Source joins](docs/joins.md) align measurements by time and filter points or
road segments by radius or district. Annual and monthly totals retain their
native resolution. Use `describe_dataset` to check the available tools.

## Run a two-hour example

Use Go 1.25 or newer and a POSIX shell. These examples use `jq` for JSON.
The first build may download Go modules. Offline use requires no API keys, model,
database, network or C compiler. Bicing import and its archive tests also
need `bsdtar` with 7z support, typically installed as libarchive-tools on
Linux. No external program is invoked during replay.

```sh
go mod download
go mod verify
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -o ./bin/ ./cmd/...
go test -count=1 ./...
bin/civic version

demo=$(go run ./examples/synthetic)
store="$demo/store"
bin/civic -store "$store" import -manifest "$demo/inputs.json" \
  -archive "$demo/2026_01Gen_XarxaSoroll_EqMonitor_Dades_1Min.zip" \
  -month 2026-01 > "$demo/snapshot.json"

jq '{snapshot_id, start:"2026-01-02T00:00:00+01:00",
     end:"2026-01-02T02:00:00+01:00", timezone:"Europe/Madrid", grain:"hour"}' \
  "$demo/snapshot.json" > "$demo/question.json"
bin/civic -store "$store" get_coverage < "$demo/question.json" > "$demo/answer.json"
jq '{rows, reporting_ids, occupied_hours, occupied_id_hours, possible_id_hours, excluded}' \
  "$demo/answer.json"
jq '{evidence_id}' "$demo/answer.json" | bin/civic -store "$store" get_evidence
```

Expected synthetic result — **4 numeric rows, 2 reporting IDs, 2 occupied
hours, 3 of 4 installation-hours**. The fifth row falls exactly at the exclusive
end. The evidence includes the source digest, clock checks, counting rule,
warnings and result digest. Keep the store to look up that receipt later.

## Query a public portal

With the binaries and store from the example above, try this [Generalitat query](docs/portals.md#annual-record-counts). Only the first command uses the network.

```sh
echo '{"portal":"generalitat","dataset_id":"2gws-ubmt","group_by":"any","limit":20}' |
  bin/civic -store "$store" -online capture_portal > "$demo/years.json"
jq '{capture_id}' "$demo/years.json" | bin/civic -store "$store" replay_portal |
  jq '{matched_records,rows,more}'
jq '{capture_ids:[.capture_id]}' "$demo/years.json" |
  bin/civic -store "$store" profile_portal | jq '.time'
```

[Join two public queries](docs/portal-joins.md) to compare Barcelona planting dates with nearby air stations. The example captures all filtered pages, verifies them offline and distinguishes row counts from distinct point pairs.

## Join files and boundaries

[Import local tables and export matches](docs/bulk-joins.md) with `import_table` and `export_join`. The same `profile_portal` and `join_portals` tools accept saved pages, whole files and ordered file partitions, up to 500,000 rows per materialized input. [Stream up to 10 million rows](docs/scaling.md#stream-the-left-table) on the left with explicit keys. A [Barcelona example](docs/bulk-joins.md#assign-addresses-to-districts) places addresses inside administrative boundaries and compares the assignments with published codes. The CLI controls disk paths. The MCP server receives digest IDs.

## Explore Catalonia

The [municipal coverage table](docs/catalonia.md) lists 14 more cities, with
two school directory editions per city and selected air and weather captures.
[Join municipal sources](docs/catalonia.md#join-air-weather-and-school-locations) to find nearby stations, check shared calendar dates and replay the result. The [Vic request](examples/vic-join.json) uses a school code as its centre.
The default registry includes Barcelona and all 14 municipal packs. No city
files are downloaded on startup.

[Hourly NASA POWER weather](docs/power.md) adds an explicit gridded alternative to XEMA. All 15 packs have 720 complete hours in April 2025 across seven distinct model series. The [regional check](docs/power.md#check-the-whole-region) maps 947 municipal seats to 22 cells. With the city captures installed, run `sh examples/power-coverage.sh "$store" 2025-04 | jq 'del(.results)'` offline.

```sh
echo '{}' | bin/civic -store "$store" list_cities
echo '{"city":"Girona"}' | bin/civic -store "$store" discover_sources
echo '{"source_key":"girona-schools-2024"}' |
  bin/civic -store "$store" -online prepare_dataset
echo '{"question":"map schools in Girona 2024"}' |
  bin/civic -store "$store" plan_query |
  jq -e 'select(.status=="ready" and .tool=="get_geojson") | .map_arguments' |
  bin/civic -store "$store" get_geojson
```

## Try real Barcelona sources

The [source pack guide](docs/packs.md) walks through an address, a 500 m circle,
an April 2025 noise and Bicing query, a map and [portable evidence](docs/versions.md).
For a different city, start with the [declarative table example](examples/xema-points.json)
and supply a reviewed public CSV or flat JSON source.

## Scan a catalogue

The [operator scan](docs/portal-catalog.md) checks one public route per dataset, saves bounded samples for offline replay and indexes field profiles. Use `search_portal_catalog` over CLI or MCP to find partners and pass a suggested request to `join_portals`. Inspect the sample and source dates before drawing conclusions.

## Reproduce a research dataset

The offline CLI commands `index_research` and `prepare_research` write a private, versioned dataset. See the [complete workflow](docs/research.md) for a reproducible manifest, the replay script, optional weather checks and the coverage report. Transport other queries and joins with [`export_replay` and `import_replay`](docs/replay.md). All four commands are operator-only.

[Research Edition P1](docs/research-p1.md) verifies Barcelona district profiles, supplementary CityBikes changes and weather tiers. Its [separate measurement reader](docs/research-window.md) serves only `list_areas` and `read_window` from an operator-prepared directory. Use it with an isolated client for measurement-only rehearsals.

[Research Edition P2](docs/research-p2.md) checks a development-only release over MCP stdio and a direct control. The operator supplies a private [monthly plan](docs/research-partitions.md) and window list, then verifies the completed receipt against the original panel. The public examples use synthetic assignments. Keep study plans, keys, crosswalks, exports and receipts outside the checkout or under `.local/`.

## Connect a client

Launch `bin/civic-data-mcp -store "$store"` from the same shell or configure
your MCP client with absolute paths for the executable and the store.
Give the client the snapshot ID from the import. Supply the contents of
`question.json` as the `get_coverage` arguments. Pass the returned
`{"evidence_id":"…"}` to `get_evidence`. Use `search_datasets` to find publisher editions or supply the snapshot
ID directly for the synthetic demo. This default configuration exposes 43 read-only tools. The operator can add
`-online` to enable nine additional tools with the built-in registry. The MCP tools that write to the local store are `capture_portal`, `prepare_dataset`, `prepare_gtfs` and `capture_gtfs`.
Paths and custom packs stay under operator control.

```json
{
  "mcpServers": {
    "civic-data": {
      "command": "/absolute/path/to/bin/civic-data-mcp",
      "args": ["-store", "/absolute/path/to/store"]
    }
  }
}
```

Run `go test -count=1 -v ./integration -run TestSyntheticStdio` for a real
Go SDK client that starts two successive server processes, discovers the
tools, checks errors and compares structured responses to the CLI.
See [v1 input and output schemas](schemas/v1.json) or run `bin/civic schemas`.
The [online schemas](schemas/online-v1.json) are available with `bin/civic -online schemas`.

## Check a contribution

From the repository root, run `python3 -B scripts/check_public.py` **after staging** and before pushing. It checks the index for files excluded by this repository, parses staged JSON and rejects known operator schemas even under new filenames. Review the diff yourself for secrets and unpublished material. A failed CI check cannot undo a public push.

[CI](.github/workflows/ci.yml) verifies modules, builds every command, compares both schema files with the CLI and runs the Go and Python suites on Linux. For the Python tests, install DuckDB 2.0.1 in a virtual environment and run `python3 -B -m unittest discover -s scripts`. Private archive checks and the macOS isolation rehearsal are opt-in and do not run in CI.

## Use your own copy

See the [Barcelona noise guide](docs/barcelona.md) and [Bicing guide](docs/bicing.md)
for pin formats, April commands and optional independent regression tests.
The repository contains no municipal data. Keep inputs and stores outside
your checkout. Trust the operator who supplies both the pins and the store.

## Extend coverage

Adapters follow a data source and its format. The same receipt mechanism
can serve municipal, regional or national publishers. In April 2025 the
[Dispensari station](docs/port-weather.md) supplied 720 complete numeric
hours without individual quality flags. The [XEMA capture](docs/spatial.md#april-xema-check)
supports 48 validated hours per station. Both sources are available separately.
See [design and limits](docs/design.md) and [approaches considered](approaches.md).

## License

[MIT](LICENSE) covers this project's original code and documentation.
Dependencies retain their licenses. Publisher data has separate terms.
Independent project with no publisher endorsement.
