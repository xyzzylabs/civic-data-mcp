# Civic Data MCP

[![CI](https://github.com/xyzzylabs/civic-data-mcp/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/xyzzylabs/civic-data-mcp/actions/workflows/ci.yml) &nbsp; [**0.57.0**](docs/release-0.57.0.md) (local candidate) · [Go 1.26+](go.mod) · [MIT](LICENSE)

**A Model Context Protocol server and Go CLI for public data.**

Search [newspaper pages, archive records and open data together](docs/timeline.md). Follow a place or organization across years, join sources by location and time, and compare trends across regions. Explore local CSV and Parquet data with maps, charts and summaries linked to their sources. The CLI and MCP server accept the same JSON requests. Both work offline by default.

[Install](#install) · [Connect an MCP client](#connect-a-client) · [Modules](docs/modules.md) · [Tool reference](docs/tools.md) · [Documentation](docs/README.md)

## Choose a distribution

| | Universal | Full |
| --- | --- | --- |
| Best for | Local tables and custom deployments | Built-in regional sources and public portal access |
| Default tools | 3 for table access and module inventory | 89 offline tools |
| Configuration | Choose from [20 providers](docs/modules.md#add-a-provider) and load regional metadata separately | Select a [tool profile](docs/local-readiness.md#start-with-a-small-tool-list) and use the built-in catalog or a custom pack |
| Network access | Offline | Optional `-online` flag adds 24 tools to the default configuration |

The [regional packs](docs/packs.md) contain metadata and checksums for 139 source entries across [15 municipalities](docs/catalonia.md). Starting the server does not download the data.

## Install

Build the full CLI and stdio server from the [repository root](docs/clients.md#build-and-test-the-project) with **Go 1.26+**. Use the latest patch of a supported Go release for security fixes in the standard library. The first build may download Go dependencies.

```bash
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -o ./bin/ ./cmd/civic ./cmd/civic-data-mcp
bin/civic version
```

For a smaller installation, [build the universal host](docs/modules.md#build-a-host-with-no-regional-code) and enable only the providers you need.

## Connect a client

Create a private store or set `store` to an existing one. Run these commands from the same directory using Bash and `jq`.

```bash
store="$HOME/.local/share/civic-data-mcp"
mkdir -p -m 700 "$store"
jq -n --arg exe "$PWD/bin/civic-data-mcp" --arg dir "$store" \
  '{mcpServers: {"civic-data": {command: $exe, args: ["-store", $dir, "-profile", "core"]}}}'
```

Merge the generated entry into your client's `mcpServers` configuration. The client starts the server over stdio. The `core` profile exposes 40 read-only tools. Call `doctor` with `{}` to check the connection and inspect the store.

[Client setup and troubleshooting](docs/clients.md) · [Local HTTP and MCP Apps](docs/mcp-apps.md) · [All profiles](docs/local-readiness.md) · [Upgrade from 0.56.0](docs/modules.md#upgrade-from-0560)

## Capabilities

| Area | Documentation |
| --- | --- |
| Data discovery | [Find a source from a question](docs/find-source.md) · [Fetch missing samples](docs/acquire-source.md) · [18 public portals](docs/portals.md) · [API discovery](docs/sourcedir.md) · [Search and preview](docs/explore.md) · [Answers with sources](docs/workflows.md) |
| Spatial data | [Read GeoPackage values and geometry, join layers or saved points](docs/resources.md#read-and-join-geopackage-samples) · [Check DataStore fields](docs/barcelona-availability.md#check-nontechnical-fields) |
| Resource verification | [Compare publisher and catalogue links](docs/resources.md) · [Check annual counts and trace each value to a record](docs/resources.md#read-an-answer) |
| Historical geography | [Compare aerial imagery](docs/orthophotos.md) · [Query cadastral buildings and courtyards](docs/cadastre.md) |
| Visual sources | [Build a ZIP with credits](docs/source-packages.md) · Check [direct archive permissions](docs/archive-permissions.md) · [Find alternatives for excluded images](docs/source-packages.md#find-alternatives) · [Compare historical orthophotos](docs/orthophotos.md) |
| Public archives | [Reference-only sources and ICRC](docs/archives.md#reference-only-sources) · [Find images and check rights](docs/archive-images.md) · [Trace events](docs/events.md) · [Ranked historical search](docs/timeline.md) · [Catalog search](docs/explore.md#search-data-and-archives-together) · [Catalan press archives](docs/catalan-press.md) · [Full-text search and OCR](docs/newspapers.md) · [Dates and historical names](docs/historical-search.md) · [Europeana, Filmoteca, Biblioteca de Catalunya, city exhibitions and historical newspapers](docs/archives.md) |
| Offline clock checks | [Check paired UTC and local timestamps](docs/clock-audit.md) · [Audit snapshot age and absence](docs/temporal-audit.md) · [Verify both reports](examples/audit-consumer/README.md) |
| Sample inspection | [Find time series, cubes and geographic data](docs/source-structures.md) · [Check rows, time intervals and dimensions](docs/inspect-sample.md) |
| Comparisons | [Match measurements across publishers](docs/semantics.md) · [Publisher methods](docs/method-extraction.md) · [Check values](docs/sample-comparison.md) · [Select a source](docs/source-selection.md) · [Track revisions](docs/source-history.md) · [Units](docs/units.md) · [Indicators and territories](docs/indicators.md) · [Potential factors](docs/factors.md) |
| Table analytics | [CSV and Parquet](docs/table-analytics.md) · [Statistics and pivots](docs/analytics.md) · [Large joins](docs/disk-joins.md) |
| Results | [Maps and charts](docs/mcp-apps.md#interactive-results) · [CSV, GeoJSON and Parquet exports](docs/workflows.md#export-rows-locally) |
| Geography and time | [Radius queries](docs/spatial.md) · [Polygon intersections](docs/bulk-joins.md) · [Period comparisons](docs/comparison.md) |
| Mobility | [Bicing](docs/bicing.md) · [Traffic](docs/barcelona-traffic.md) · [District flows](docs/mitms-flows.md) · [GTFS and GTFS-RT](docs/gtfs-rail.md) · [Routes and accessibility](docs/transportnet.md) |
| Environment | [Noise](docs/barcelona.md) · [Weather](docs/port-weather.md) · [Air quality](docs/catalonia.md#inspect-observations) |
| Research | [Research Edition](docs/research.md) · [Coverage reports](docs/research-coverage.md) · [Join quality](docs/join-quality.md) |

## Contributing

See the [architecture](docs/architecture.md) and [build and test instructions](docs/clients.md#build-and-test-the-project). After staging, run `python3 -B scripts/check_public.py` and review `git diff --cached` for private material. Keep stores, captures, locks and exports outside version control.

## License

[MIT](LICENSE) covers the original code and documentation. Dependencies retain their licenses. Publisher data has separate terms. This independent project has no publisher endorsement.
