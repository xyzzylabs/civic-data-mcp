# Civic Data MCP

Query public datasets from a Go CLI or an MCP stdio server. Import local files, check coverage, join observations by place and time, and replay the evidence offline. Both clients use the same engine.

**0.34.0** separates [regional metadata](docs/modules.md#select-regional-metadata) from the universal host and all 12 optional executables. Select providers for operations and JSON packs for reviewed releases, names and aliases. The full distribution keeps its built-in catalog, import workflows and profiles.

```sh
# From the project root after go mod download
bash scripts/build_universal.sh bin/selected discovery native
u="$PWD/bin/selected"
store=$(mktemp -d)
echo '{}' | "$u/civic" -store "$store" -module "$u/modules/civic-discovery" list_cities
echo '{}' | "$u/civic" -store "$store" -module "$u/modules/civic-discovery" \
  -pack "$PWD/internal/packs/catalonia/vic.json" list_cities
```

The first call lists zero cities. The second lists Vic and reports how many reviewed releases are installed. Loading metadata leaves the store empty. See [the module list](docs/modules.md#add-a-provider), [how to upgrade Extended](docs/modules.md#upgrade-from-0330) and [how to lock a configuration](docs/modules.md#pin-an-installation). To build both distributions, all providers and the separate metadata files, run `bash scripts/build_local.sh bin/0.34.0` with cached dependencies.

| Start here | What you can do |
|---|---|
| [Shared engine](docs/architecture.md) | [Connect a client](#connect-a-client), choose a [profile](docs/local-readiness.md) or look up a [tool](docs/tools.md). |
| [Bring your own data](docs/packs.md#add-a-local-table-without-go) | Use a declarative source pack or import [CSV and Parquet tables](docs/scaling.md). |
| [Public portals](docs/portals.md) | Opt into network access to search 17 portals and save verified pages. |
| [Regional adapters](internal/adapters/) | Explore [Barcelona](#try-real-barcelona-sources), [Catalonia](#explore-catalonia) and [national sources](docs/national-portals.md). |
| [Research Edition](docs/research.md) | Build and verify a private Barcelona panel with explicit gaps and quality masks. |

[All guides](docs/README.md) · [Examples](examples/README.md) · [Operator scripts](scripts/README.md) · [How to contribute](#check-a-contribution)

## Run a two-hour example

The remaining examples use the **full distribution**. See the [standalone table example](docs/modules.md#import-and-verify-a-local-table) for the universal host.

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

## Connect a client

Launch `bin/civic-data-mcp -store "$store"` from the same shell or configure
your MCP client with absolute paths for the executable and the store.
Give the client the snapshot ID from the import. Supply the contents of
`question.json` as the `get_coverage` arguments. Pass the returned
`{"evidence_id":"…"}` to `get_evidence`. Use `search_datasets` to find publisher editions or supply the snapshot
ID directly for the synthetic demo. This default configuration exposes 45 read-only tools. The operator can add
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

[Import local tables and export matches](docs/bulk-joins.md) with `import_table` and `export_join`. The same `profile_portal` and `join_portals` tools accept saved pages, whole files and ordered file partitions, up to 500,000 rows per materialized input. [Stream up to 10 million rows](docs/scaling.md#stream-the-left-table) on the left with explicit keys, or use a [temporary disk index](docs/disk-joins.md) for two large inputs. A [Barcelona example](docs/bulk-joins.md#assign-addresses-to-districts) places addresses inside administrative boundaries and compares the assignments with published codes. The CLI controls disk paths. The MCP server receives digest IDs.

## Scan a catalogue

The [operator scan](docs/portal-catalog.md) checks one public route per dataset, saves bounded samples for offline replay and indexes field profiles. Use `search_portal_catalog` over CLI or MCP to find partners and pass a suggested request to `join_portals`. Inspect the sample and source dates before drawing conclusions. For previously matched two-axis pairs, [expand the samples and check quality](docs/catalog-expansion.md).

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
The [Barcelona catalogue](docs/search.md) includes 38 native datasets and feeds. See [measurements and mobility](docs/tools.md#regional-data-and-measurements) for examples and limitations.

## Reproduce a research dataset

The offline CLI commands `index_research` and `prepare_research` write a private, versioned dataset. See the [complete workflow](docs/research.md) for a reproducible manifest, the replay script, optional weather checks and the coverage report. Transport other queries and joins with [`export_replay` and `import_replay`](docs/replay.md). All four commands are operator-only.

[Research Edition P1](docs/research-p1.md) verifies Barcelona district profiles, supplementary CityBikes changes and weather tiers. Its [separate measurement reader](docs/research-window.md) serves only `list_areas` and `read_window` from an operator-prepared directory. Use it with an isolated client for measurement-only rehearsals.

[Research Edition P2](docs/research-p2.md) checks a development-only release over MCP stdio and a direct control. The operator supplies a private [monthly plan](docs/research-partitions.md) and window list, then verifies the completed receipt against the original panel. The public examples use synthetic assignments. Keep study plans, keys, crosswalks, exports and receipts outside the checkout or under `.local/`.

## Check a contribution

From the repository root, run `python3 -B scripts/check_public.py` **after staging** and before pushing. It checks the index for files excluded by this repository, parses staged JSON and rejects known operator schemas even under new filenames. Review the diff yourself for secrets and unpublished material. A failed CI check cannot undo a public push.

[CI](.github/workflows/ci.yml) verifies modules, builds every command, compares the three schema files with the CLI and runs the Go and Python suites on Linux. For the Python tests, install DuckDB 2.0.1 in a virtual environment and run `python3 -B -m unittest discover -s scripts`. Private archive checks and the macOS isolation rehearsal are opt-in and do not run in CI.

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
