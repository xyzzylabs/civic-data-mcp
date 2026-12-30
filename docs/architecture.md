# Repository architecture

The project ships one Go module and two distributions. Each has a CLI and MCP server with a common registry. The [universal distribution](modules.md) loads external providers only when requested. The full distribution links the original application. Publishers can share the same query engine while keeping their own formats, geographic identifiers and quality rules. Start at the layer that owns the change.

| Component | Responsibility |
|---|---|
| [Universal CLI](../cmd/civic-universal/), [MCP](../cmd/civic-universal-mcp/) and [host](../internal/universal/) | Register three generic table and discovery operations plus the explicitly enabled [provider tools](../internal/module/). |
| [Shared stdio and HTTP transports](../internal/stdio/) | Advertise the selected registry, bound concurrent requests and return matching text and structured JSON. |
| [Full CLI](../cmd/civic/) and [MCP server](../cmd/civic-data-mcp/) | Parse client input and deliver results. The CLI also owns file paths and operator commands. |
| [Workflow](../internal/workflow/) | Bind reviewed plans to enabled readers on the same store. Only the CLI can export files. |
| [Explore](../internal/explore/) and [analytics](../internal/analytics/) | Search local holdings and catalogs, inspect rows and compute descriptive statistics. Both are optional in the universal distribution. |
| [Source directories](../internal/sourcedir/) and [operator import](../cmd/civic-directory/) | Capture one publisher metadata document outside MCP. Identify routes and compare editions offline. |
| [Indicators](../internal/indicators/) and [factors](../internal/factors/) | Match definitions, compare territories and screen changes in aligned time series. |
| [Transport network](../internal/transportnet/) | Compute journeys and reachability from one verified static timetable. |
| [Domain tool definitions](../internal/providers/) | Share typed constructors, request constraints and descriptions between the full registry and the independent offline executables. |
| [Contracts](../internal/contracts/) and [provider protocol](../internal/module/) | Apply schema rules and object checks before opening the store. Validate manifests, names, pinned executable digests and response schemas. |
| [Service](../internal/service/) | Assemble [profiles](local-readiness.md), apply input and output limits, expose [tool schemas](tools.md) and dispatch queries. |
| [Core](../internal/core/) | Verify snapshot bytes, [read and aggregate pinned files](../internal/core/tables/), read bounded archives, dial public HTTPS endpoints, compute local distances and define the field review contract. |
| [Query packages](../internal/portaljoin/) | Join pages and tables. [Catalog analysis](../internal/portalcatalog/) checks samples, expansions and lineage. [Layers](../internal/layers/) aligns native measurements. |
| [Portal connectors](../internal/portals/) and [table readers](../internal/tabular/) | Parse supported formats and verify saved responses. These packages include both shared parsers and provider-specific formats. |
| [Adapters](../internal/adapters/) | Interpret source formats, identifiers and quality exceptions. The root package dispatches field rules by publisher. |
| [Pack library](../internal/packs/), [catalog](../internal/catalog/) and [acquisition](../internal/acquire/) | Select pinned releases and searchable metadata. Only an operator may enable remote acquisition or supply a pack path. |
| [Resource verification](resources.md) | The operator imports public metadata and pins file bytes. The optional `resources` provider reuses `payloadcheck` and `annualtable` for offline audits and joins. Only the full online host can fetch operator-approved files. |
| [Clock diagnostics](clock-audit.md) and [roster coverage](temporal-audit.md) | Separate offline operator commands with independent CSV and JSON contracts. The server receives no file access. |
| [Research Edition](../internal/research/) and [window reader](../internal/window/) | Prepare private panels and expose selected measurements. See the [operator scripts](../scripts/README.md) for separate workflows. |

## Where regional code lives

| Scope | Implementation | Configuration and examples |
|---|---|---|
| Barcelona | [Bicing, equipment, gauges, noise, road traffic, places, rail and bike context, field rules](../internal/adapters/barcelona/) | [Barcelona releases](../internal/packs/barcelona.json), [mobility checks](mobility.md) |
| Catalonia | [Generalitat, AOC and Diba field rules](../internal/adapters/catalonia/), [municipality registry](../internal/packs/catalonia/) | [Municipal packs](catalonia.md), [Vic join](../examples/vic-join.json), [Idescat](idescat.md) |
| Spain | [District mobility and FGC/Renfe railway readers](../internal/adapters/spain/) | [Flow examples](../examples/flows/), [rail schedules](gtfs-rail.md) |
| Multiple providers | [Weather adapters](../internal/adapters/weather/) | [XEMA stations](../examples/xema-points.json), [Barcelona port](port-weather.md), [NASA POWER](power.md) |

The core has no imports from the adapters, service or research packages. The [boundary test](../integration/architecture_test.go) checks production imports, including files with build tags. Portal joins reach publisher field rules through the adapter registry. A point comparison uses [shared distance math](../internal/core/geo/) and never constructs a bike station. Portal HTTP requests use [bounded transport](../internal/core/publichttp/) without loading the acquisition library. Each connector retains control of permitted endpoints and redirects.

The [standalone build test](../integration/universal_test.go) checks the transitive dependency graph of both hosts and scans compiled bytes for regional packs. The standalone host can be built with the regional source directories absent. Each optional module starts as an operator-selected executable. The client cannot change the module list or the store. A separate process still has OS access as the operator.

The [provider contract test](../integration/domain_contract_test.go) checks all 29 former Extended tool definitions against the full schemas. The individual executables share reader packages. For example, [diagnostics](../internal/diagnostics/) verifies local inputs using [native readers](../internal/native/) and [evidence](../internal/evidence/) reconstructs results with their original engines. They do not start a second provider or import the service registry.

The [operator-selected packs](modules.md#select-regional-metadata) have their own lifecycle. The host freezes absolute paths and digests. The [provider initializer](../internal/regionprovider/) loads [validated descriptors](../internal/regions/), [search terms](../internal/catalog/) and [municipal release fingerprints](../internal/regionpins/) once per provider invocation. Regional adapters still own parser identities, coordinate conventions and quality rules. Only the full distribution embeds the compatibility library. Its registry hash includes the additional pack metadata.

[Discovery](../internal/directory/) describes selected releases. [Inventory](../internal/inventory/) and [planning](../internal/planner/) use the active store and its reachable readers. The full distribution also supports profiles and a custom acquisition pack. Use separate stores and OS permissions when consumers require different levels of access.

## Adding a source

Publishers with independent release cycles can implement the [versioned executable protocol](modules.md#provider-contract) in their own repository. The following steps apply to sources maintained in this tree.

1. For a new release of a supported format, start with a [declarative pack](packs.md#add-a-local-table-without-go). Select it at launch with `-pack FILE`. A new municipality often needs only a pack.
2. For a new page API, add a restricted endpoint constructor, parser, byte limits and offline replay in the [portal layer](portals.md). Preserve source digests, timestamps and native row IDs where available.
3. For a new domain format, put the reader in the appropriate adapter package. Keep units, missing-value codes, time interpretation and publisher exceptions there. Reuse an existing tool unless a new operation is necessary.
4. For a previously unknown field exception, verify the publisher and dataset ID. Link to evidence, scope the rule to that publisher and test that unrelated sources keep their original interpretation.
5. Exercise the CLI and stdio on identical fixtures. Check the [schemas](../schemas/), digest mismatch and offline replay. See the [contribution checks](../README.md#contributing).

## Upgrading from 0.30.0

The full CLI and server keep their executable names and store layout. Build into a fresh directory. The reviewed source pins and their order are preserved. Existing observations need no migration.

The [source fingerprint](local-readiness.md) changes when Go packages move. The full registry digest also changes because it covers the serialized packs, including catalog entries and aliases. The universal host fingerprints the selected pack files in order. Compare like configurations when checking digests. For a 0.33.0 universal installation, [replace Extended and create a fresh lock](modules.md#upgrade-from-0330).
