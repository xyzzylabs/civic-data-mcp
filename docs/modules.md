# Universal host and optional providers

The 0.57.0 candidate has two distributions. The universal host starts with three offline tools and zero regional providers. The full distribution retains its built-in registry, operator commands, profiles and opt-in acquisition. Both use the same [MCP transports](../internal/stdio/) and [pinned table readers](../internal/core/tables/).

For a working client configuration, try [one city with discovery](clients.md#select-one-city). To move an existing installation, see [upgrading from 0.33.0](#upgrade-from-0330).

| Operator choice | What it controls | Example |
| --- | --- | --- |
| `-module` | Which trusted executable supplies tools | `civic-discovery` adds three catalog tools |
| `-pack` | Which metadata those tools can use | `vic.json` describes five datasets |
| `-store` | Where the host and providers read observations by default | A private directory containing imported snapshots |
| `-module-store` | Where one provider reads instead | A separate store of portal captures |
| `-module-lock` | Which executables and metadata files must match the saved checksums | A [private lock](#pin-an-installation) replaces `-module` and `-pack` flags |

## Build a host with no regional code

Run at the repository root with Go 1.26 or newer. Cache dependencies with `go mod download` once if needed. The build script runs with `GOPROXY=off` and expects a fresh output directory.

```sh
set -eo pipefail
umask 077
u="$PWD/bin/standalone"
bash scripts/build_universal.sh "$u"
store=$(mktemp -d)
"$u/civic" schemas | jq 'map(.name)'
echo '{}' | "$u/civic" -store "$store" list_modules
```

With no flags, the inventory has an empty `modules` array. The host never scans the installation directory for providers. The CLI and MCP tools are [list_modules, read_table and aggregate_table](../schemas/universal-v1.json).

### Import and verify a local table

The following data are synthetic. Replace the illustrative URL, date and checksum with a verified release pin before using a public source.

```sh
printf 'site,value\n01,0.10\n01,0.20\n02,\n' > "$store/demo.csv"
digest=$(shasum -a 256 "$store/demo.csv" | cut -d ' ' -f1)
jq -n --arg hash "$digest" '{dataset_id:"demo",format:"csv",
  url:"https://example.org/demo.csv",access_date:"2024-06-01",sha256:$hash}' |
  "$u/civic" -store "$store" import_table -archive "$store/demo.csv" > "$store/import.json"
jq '{table_id,limit:2}' "$store/import.json" | "$u/civic" -store "$store" read_table
jq '{table_id,group_by:["site"],value:"value"}' "$store/import.json" |
  "$u/civic" -store "$store" aggregate_table | jq '.numeric'
```

The example keeps `01` as text, reports a decimal sum of `0.3` and counts one missing value. Each read checks the whole file digest, including pages beyond the last row. CSV and [flat Parquet](scaling.md#read-and-write-parquet) share the table IDs and aggregation receipts of the full CLI. Page queries can select up to 64 visible columns and 20 rows. Import and `export_parquet -out FILE` are CLI operations. Use the full CLI for JSON and GeoJSON imports.

### Start an MCP server

```sh
"$u/civic-data-mcp" -store "$store"
```

The server waits for a client on stdio. In normal use the [MCP client](clients.md) starts the executable with these arguments. No HTTP port, background service or network credential is required.

## Add a provider

Build just the executable you need. The host stays unchanged.

```sh
mkdir -p "$u/modules"
CGO_ENABLED=0 go build -trimpath -o "$u/modules/civic-barcelona" ./cmd/civic-barcelona
echo '{}' | "$u/civic" -store "$store" -module "$u/modules/civic-barcelona" list_modules
```

For a new installation with all three regional executables, run `bash scripts/build_universal.sh bin/regions barcelona catalonia spain`. For both distributions and all 20 providers, use `bash scripts/build_local.sh bin/0.57.0`. In that layout the universal commands and their optional providers live under `bin/0.57.0/universal/`. Building a provider leaves it disabled.

| Provider | Added operations | Data |
|---|---:|---|
| [Barcelona](../cmd/civic-barcelona/) | 5 | Noise and Bicing coverage, station history, observation receipts, TRAMS and ITINERARIS, mobility gauges |
| [Catalonia](../cmd/civic-catalonia/) | 5 | [Orthophoto comparison](orthophotos.md), Selected municipal packs, Idescat search, reading and territorial or time planning |
| [Spain](../cmd/civic-spain/) | 9 | [Cadastral buildings](cadastre.md), MITMS district flows, FGC and Renfe schedule queries, GTFS-RT replay, matching, history and reliability |
| [Spatial](../cmd/civic-spatial/) | 7 | Place lookup, maps, source joins, railway context, hourly comparisons and spatial receipts |
| [Weather](../cmd/civic-weather/) | 2 | Hourly coverage and weather receipts |
| [Portals](../cmd/civic-portals/) | 10 | Saved pages, catalogs, history, compatibility and joins |
| [Research](../cmd/civic-research/) | 3 | Checksummed quality summaries, monthly coverage and paginated measurement tables |
| [Discovery](../cmd/civic-discovery/) | 3 | `list_cities`, `discover_sources`, `search_datasets` |
| [Native](../cmd/civic-native/) | 3 | `describe_dataset`, `query_data`, `diff_versions` |
| [Planner](../cmd/civic-planner/) | 1 | `plan_query` |
| [Diagnostics](../cmd/civic-diagnostics/) | 1 | `doctor` |
| [Evidence](../cmd/civic-evidence/) | 1 | `get_evidence` |
| [Explore](explore.md) | 5 | `search`, `list_categories`, `recommend_sources`, `related_datasets`, `preview_dataset` |
| [Analytics](analytics.md) | 4 | `analyze_table`, `pivot_table`, `compare_groups`, `analyze_series` |
| [Archives](archives.md) | 12 | [`list_archive_permissions`, `check_archive_permission`](archive-permissions.md), [`find_missing_sources`, `find_source_alternatives`, `read_source_package`](source-packages.md), [`read_archive_image`](archive-images.md), `list_archives`, `search_archive`, [`search_history`, `lookup_street_names`](historical-search.md), [`search_newspapers`](newspapers.md), [`search_timeline`](timeline.md) |
| [Indicators](semantics.md) | 9 | `semantic_catalog`, [`inspect_sample`](inspect-sample.md), `audit_equivalence`, [`find_source`](find-source.md), [`select_source`](source-selection.md), [`source_history`](source-history.md), `list_indicators`, `match_indicators`, `compare_territories` |
| [Resources](resources.md) | 4 | `audit_resources`, `answer_panel`, `read_geopackage`, `join_geopackages` |
| [Source directories](sourcedir.md) | 2 | `list_directories`, `discover_apis` |
| [Transit network](transportnet.md) | 3 | `route_transit`, `transit_isochrone`, `analyze_accessibility` |
| [Factors](factors.md) | 1 | `find_factors` |

The bare host exposes three tools. The 0.35 planner enables two additional host operations, [`execute_plan` and `answer_query`](workflows.md). With the five providers from the former Extended the host exposes 14 tools. With every provider it exposes 93, including every name in the [full offline registry](tools.md). The six additional tools are `list_modules`, `read_table`, `list_catalonia_municipalities`, `get_observation_evidence`, `get_spatial_evidence` and `get_weather_evidence`.

## Select regional metadata

Providers read only the packs selected by the operator. Supply a clean absolute path to each `civic-pack/v1` file or directory with repeated `-pack` flags. A directory contributes its direct `*.json` children in filename order. The first pack sets the default city. The [full build](../scripts/build_local.sh) copies the reviewed files into `universal/packs/`. A standalone build can use files from the checkout or another trusted location. Keep the two host executables unchanged when adding a pack.

```sh
set -eo pipefail
umask 077
u="$PWD/bin/municipal"
bash scripts/build_universal.sh "$u" discovery native planner diagnostics evidence spatial
store=$(mktemp -d)
"$u/civic" -module "$u/modules/civic-discovery" -module "$u/modules/civic-native" \
  -module "$u/modules/civic-planner" -module "$u/modules/civic-diagnostics" \
  -module "$u/modules/civic-evidence" -module "$u/modules/civic-spatial" \
  -pack "$PWD/internal/packs/barcelona.json" -pack "$PWD/internal/packs/catalonia" \
  lock_modules > "$store/municipal.lock.json"
echo '{}' | "$u/civic" -store "$store" -module-lock "$store/municipal.lock.json" list_cities
echo '{"language":"ru","query":"шум"}' | "$u/civic" -store "$store" \
  -module-lock "$store/municipal.lock.json" search_datasets
"$u/civic-data-mcp" -store "$store" -module-lock "$store/municipal.lock.json"
```

This selection adds 15 municipalities with 139 source entries. The metadata search runs even in an empty store. To work with actual releases, set `store` to an existing observation store and use the same lock path. Adding packs never downloads observations, grants network access or changes tools.

- Without packs, `list_cities` and the municipal directory are empty. `discover_sources` returns `no_packs`. Search can still find installed native snapshots by exact ID or filename and declarative tables by their stored profiles. Pack selection does not hide snapshots in a shared store.
- The [Barcelona pack](../internal/packs/barcelona.json) supplies 38 dataset descriptions, provenance links and lookup terms in four languages. The [supplemental packs](../internal/packs/catalonia/) supply municipal profiles and city aliases. The Catalonia directory lists only selected supplemental municipalities with qualifying provincial codes. To activate just Vic, use `-pack "$PWD/internal/packs/catalonia/vic.json"`.
- Native municipal joins bind known layouts to exact input pins and profiles from the selected packs. Supply the same metadata and store when reproducing a receipt. A data profile alone cannot enable a positional reader for unrelated input. [Generic tables](packs.md#add-a-local-table-without-go) retain their own field mapping.
- Each invocation accepts at most 64 documents, 2 MiB each and 8 MiB total. Directories are limited to 1,024 entries. Use regular files. Duplicate cities, municipality codes, source keys, ambiguous aliases, malformed packs or a selection with no pack-aware provider fail at startup.

## Upgrade from 0.56.0

Build the candidate in a fresh directory. The full build includes the standalone [clock checker](clock-audit.md) alongside the [snapshot audit](temporal-audit.md). Both run outside the MCP registry. The three published tool schemas, existing store and roster report format are unchanged. Rebuild the host and providers together and review new binary hashes before refreshing [module locks](#pin-an-installation).

## Upgrade from 0.55.0

Rebuild the host and providers together and refresh [module locks](#pin-an-installation). The archives provider lists [Reference-only sources](archives.md#reference-only-sources) separately from metadata adapters. Existing calls with an empty object still list all 12 archive IDs. Keep captures separate from manual links. No store migration is required.

## Upgrade from 0.54.0

Rebuild the host and providers together and refresh [module locks](#pin-an-installation). The `archives` provider can [list direct archive permissions and check a planned use](archive-permissions.md) offline. Use the full CLI to record decisions in the same private store as the [source package](source-packages.md#build-and-verify). Existing packages need no migration.

## Upgrade from 0.53.0

Build in a fresh directory and refresh [module locks](#pin-an-installation). The archives provider can [look up alternatives](source-packages.md#find-alternatives) in the same store as a partial package. The full distribution adds public metadata search and explicit replacements. No store migration is required. New image acquisitions check for competing saved rights statements before fetching a file.

## Upgrade from 0.52.0

Rebuild in a new directory and refresh [module locks](#pin-an-installation). The `archives` provider adds local [visual discovery and ZIP verification](source-packages.md). Give it the store holding the package and its underlying captures, including any orthophotos. The full CLI builds packages offline. The full stdio server keeps all store writes behind `-online`. Existing stores need no migration. Earlier image pins can require review when saved rights disagree or additional Commons permission fields fail verification.

## Upgrade from 0.51.0

Rebuild the host and providers together and refresh [module locks](#pin-an-installation). The archives provider reads [saved images](archive-images.md) and can include [event context](events.md) in `search_timeline`. Catalonia compares verified [orthophotos](orthophotos.md). Spain reads [cadastral captures](cadastre.md). Each reader needs the store that holds its input. Use the full CLI for local imports or the full distribution with the built-in catalog and `-online` for public requests. The universal host remains offline.

## Upgrade from 0.50.0

Rebuild the host and providers together and refresh [module locks](#pin-an-installation). The archives provider adds [ranked historical search](timeline.md). Route it to the store containing the saved pages, descriptions, catalog and public reference rows you want to search. Existing imports and newspaper indexes remain usable.

## Upgrade from 0.49.0

Rebuild and refresh [module locks](#pin-an-installation). Existing newspaper captures remain readable. Use the full CLI to build the [optional index](newspapers.md#use-a-persistent-index) in the store routed to `archives`. Both distributions can use that index and search for OCR variants offline. [AHCB and UAB discovery](catalan-press.md) require the full distribution with the built-in catalog and `-online`.

## Upgrade from 0.48.0

Rebuild in a new directory and refresh [module locks](#pin-an-installation). Existing captures and reference imports work unchanged. The `archives` provider gains offline newspaper search and street chronology. Use the full CLI to [import newspaper text](newspapers.md) into the same store. Only the full server with its built-in catalog and `-online` can fetch publisher OCR. External OCR tools are optional, local CLI dependencies.

## Upgrade from 0.47.0

Rebuild in a new directory and update [module locks](#pin-an-installation). Existing archive and portal pages need no conversion. The full distribution and the optional `archives` provider now support [historical search](historical-search.md). Keep the archive pages, optional registers and selected portal pages together in the store routed to `archives`. The bare host is unchanged.

## Upgrade from 0.46.0

Rebuild in a new directory and regenerate [module locks](#pin-an-installation) after reviewing the binaries. The full distribution searches saved archive descriptions alongside open data by default. For the universal distribution route both `explore` and `archives` to the same store. Use [search filters](explore.md#search-data-and-archives-together) to restrict a request. Existing captures work without conversion. The archive year filter now accepts ISO calendar dates as well as bare years. `distinct_identifiers` groups shared Europeana identifiers across archive views.

## Upgrade from 0.45.0

Rebuild in a fresh directory, verify the binaries and regenerate [module locks](#pin-an-installation). Add the optional `archives` provider to browse and search [public archive metadata](archives.md). Only the full CLI and stdio server with the built-in catalog and `-online` can save archive pages. The `indicators` provider adds [structure filters](source-structures.md) and [sample inspection](inspect-sample.md) for existing portal stores. The bare host still exposes three tools.

## Upgrade from 0.44.0

Rebuild in a fresh directory, review the executables and regenerate [module locks](#pin-an-installation). With the full CLI or stdio server, the built-in catalog and `-online`, [`acquire_source`](acquire-source.md) can fetch additional linked municipal series and verify eligible standalone samples. A single verified sample leaves the decision at `review_required`. Use `dry_run` to preview the requests. Tool counts and offline defaults are unchanged.

## Upgrade from 0.43.0

Rebuild in a fresh directory and regenerate [module locks](#pin-an-installation) after reviewing the executables. If you run the full CLI or stdio server with the built-in catalog and `-online`, every profile now includes [`acquire_source`](acquire-source.md). It can download missing samples, write to the store and rerun source selection. Use `dry_run` to preview requests. The universal host stays offline and the [`choose_source` prompt](mcp-apps.md#resources-and-prompts) still uses saved data only.

## Upgrade from 0.42.0

Rebuild the host and providers in a fresh directory, review the executables and regenerate [module locks](#pin-an-installation). The [indicators provider](semantics.md) adds [`find_source`](find-source.md) for discovering candidates from a question and comparing the saved evidence with `select_source`. Loading this provider alone now gives the universal host 12 tools. The full distribution includes `find_source` in every profile. Both builds offer the [`choose_source` prompt](mcp-apps.md#resources-and-prompts) when the tool is enabled.

## Upgrade from 0.41.0

Rebuild the host and providers in a fresh directory, review the executables and regenerate [module locks](#pin-an-installation). The [indicators provider](semantics.md) adds [`select_source`](source-selection.md) for choosing among saved sources based on coverage, quality and provenance. The full distribution includes `select_source` in every profile.

## Upgrade from 0.39.0

Rebuild the host and providers in a fresh directory. Review their fingerprints and regenerate [module locks](#pin-an-installation). The [indicators provider](semantics.md) adds [`source_history`](source-history.md) for reviewing saved editions and changes in values. The full distribution includes `source_history` in every profile. Review publisher update dates alongside observed values when checking whether a republished dataset may be out of date.

## Upgrade from 0.38.0

Rebuild the host and providers together in a fresh directory. Review the executables and regenerate module locks. The indicators provider now reads [publisher documentation](method-extraction.md) and [compares expanded samples](sample-comparison.md). These additions change report digests. Existing captures and mappings remain readable. The full distribution adds an optional one-page mode to `civic-expand`. Both MCP distributions keep their existing tool counts.

## Upgrade from 0.37.0

Rebuild the host and providers together and regenerate any module locks. The indicators provider adds [measurement matching](semantics.md#compare-measurements-across-publishers), [unit conversions](units.md) and [municipality code resolution](territory-matching.md). Existing tool names, pins and mappings still work. Counts and response digests can change. A verified installed [XVPCA release](indicators.md#compare-station-pollutants) contributes station and pollutant definitions. Use the same store and pack selection when comparing results across clients.

## Upgrade from 0.36.0

Build in a fresh directory and regenerate [locks](#pin-an-installation) after reviewing the new executables. The existing `indicators` provider includes [semantic inventory and equivalence checks](semantics.md). Use `comparison_only:true` in `list_indicators` for the previous comparison-focused list. Use the same store for a catalog and any publisher documents you want to join. Existing captures and packs remain readable.

## Upgrade from 0.35.0

Build in a fresh directory and regenerate [locks](#pin-an-installation) for the executables you choose. No store migration is required. Add `indicators`, `sourcedir`, `transportnet` or `factors` independently. The operator command [civic-directory](sourcedir.md) runs separately from the providers. Give `explore` access to the same store as `sourcedir` to search imported metadata. The universal host still starts with three tools.

## Upgrade from 0.34.0

Build in a fresh directory, use the 0.35 planner for reviewed execution and regenerate [locks](#pin-an-installation) after reviewing the executables. Existing data stores and packs are reusable. To add discovery and statistics independently, pass `explore` or `analytics` to the build script. Neither requires a regional provider. The host serves [resources, prompts and charts](mcp-apps.md) for active tools.

## Upgrade from 0.33.0

Replace `civic-extended` with `discovery native planner diagnostics evidence`. Choose only the providers you need. The old Extended and its replacements publish duplicate tool names. The host rejects that combination. Enable `spatial` for joins, `weather` for weather queries or any other reader required by the plan. To reproduce the old city library, select Barcelona first and the Catalonia directory second. Include the pack flags when creating a fresh lock. Keep existing capture stores unchanged.

A plan is executable only if its reader is enabled for the same store. Otherwise `plan_query` returns a blocker with no executable arguments. `doctor` describes its own same-store tool set, executable build, schema digest and ordered metadata fingerprint. It checks bytes when requested, then flags unavailable follow-up operations with `tool:<name>`. `search_datasets` also withholds those invocation arguments. A snapshot description still reports the operations compatible with its format. Check the active tool list before dispatch.

General receipt replay uses the evidence provider's store. For separate roots, route geo1, cmp1 and jn1 to `get_spatial_evidence`, wx1 to `get_weather_evidence` and Barcelona coverage or history to `get_observation_evidence`. Previous 0.33.0 binaries remain usable with their own locks. New metadata fields require a current reader.

## Domain providers

The following example starts the four analytical providers with separate stores. No packs are selected. Add the relevant metadata flags to the lock command for municipal joins.

```sh
set -eo pipefail
umask 077
u="$PWD/bin/domains"
bash scripts/build_universal.sh "$u" spatial weather portals research
store=$(mktemp -d)
mkdir "$store/spatial" "$store/weather" "$store/portals" "$store/research"
"$u/civic" -module "$u/modules/civic-spatial" -module "$u/modules/civic-weather" \
  -module "$u/modules/civic-portals" -module "$u/modules/civic-research" \
  lock_modules > "$store/domains.lock.json"
"$u/civic" -module-lock "$store/domains.lock.json" schemas | jq 'map(.name)'
"$u/civic-data-mcp" -store "$store" -module-lock "$store/domains.lock.json" \
  -module-store "spatial=$store/spatial" -module-store "weather=$store/weather" \
  -module-store "portals=$store/portals" -module-store "research=$store/research"
```

The example creates empty directories for discovery. Use the same flags for CLI queries and MCP. To query real inputs, point each store at an existing local export or capture.

- **Spatial** exposes `resolve_place`, `get_geojson`, `query_spatial`, `compare_periods`, `join_sources`, `join_gtfs_context` and `get_spatial_evidence` (geo1, cmp1 and jn1). [Railway joins](gtfs-context.md) read the schedule and measurements from the spatial store. Spatial reads selected Catalan municipal release pins for safe [municipal joins](catalonia.md). It can join installed weather observations without launching the weather provider.
- **Weather** exposes `get_weather_coverage` and `get_weather_evidence` (wx1). The reader handles [port observations](port-weather.md), XEMA and [POWER estimates](power.md). It retains elapsed hours across daylight saving transitions and distinguishes precipitation gaps from zero.
- **Portals** exposes `replay_portal`, `search_portal_catalog`, `read_catalog_matrix`, `read_catalog_expansion`, `get_portal_history`, `plan_portal_join`, `profile_portal`, `check_compatibility`, `assess_join_quality` and `join_portals`. Keep reports, captures, referenced tables and required territorial inputs together. [Network capture](portals.md) remains an explicit full-distribution operation.
- **Research** exposes `get_research_quality`, `get_research_coverage` and `read_research_panel`. Supply the pinned report or [complete export](research.md) in a private store. The reader verifies the private mapping during coverage checks. Only `panel`, `sensors` and `links` can be requested as tables. Preparation and export stay with the operator.

To replay an existing weather request and its receipt with just one executable, set `weather_store` and `query` to an absolute store directory and the request JSON file.

```sh
"$u/civic" -store "$weather_store" -module "$u/modules/civic-weather" \
  get_weather_coverage < "$query" | jq '{evidence_id}' | \
  "$u/civic" -store "$weather_store" -module "$u/modules/civic-weather" get_weather_evidence
```

## Assign stores

Providers use the default store unless assigned their own. Start the server with repeated flags. Use absolute provider paths and absolute paths for store overrides.

```sh
u="$PWD/bin/0.57.0/universal"
"$u/civic-data-mcp" -store "$store" \
  -module "$u/modules/civic-barcelona" -module-store "barcelona=$city_store" \
  -module "$u/modules/civic-catalonia" -module-store "catalonia=$region_store"
```

The operator supplies `city_store` and `region_store`. For example, use the [Barcelona mobility store](mobility.md) and an [Idescat capture store](idescat.md). A tool can access only its assigned store through the protocol. Joins and general evidence replay need the relevant input receipts in the same store as the operation. For Barcelona coverage and station history, `get_observation_evidence` uses the Barcelona store directly. Provider selection never imports data.

## Pin an installation

Use trusted executables from an operator-controlled directory. Creating a lock runs discovery, so verify their origin first. The lock contains absolute paths, module names, the ordered pack list and SHA-256 digests. A lock records individual files. New files in the original directory have no effect on a locked run. Use either a lock or explicit module and pack flags. Store overrides remain separate. Keep it private. After an intentional upgrade, review the new executables and generate a new lock.

```sh
"$u/civic" -module "$u/modules/civic-barcelona" -module "$u/modules/civic-spain" \
  lock_modules > "$store/providers.lock.json"
echo '{}' | "$u/civic" -store "$store" -module-lock "$store/providers.lock.json" list_modules
```

Example MCP client configuration after substituting real absolute paths.

```json
{
  "mcpServers": {
    "civic": {
      "command": "/absolute/path/to/universal/civic-data-mcp",
      "args": [
        "-store", "/absolute/path/to/store",
        "-module-lock", "/absolute/path/to/providers.lock.json",
        "-module-store", "barcelona=/absolute/path/to/city-store",
        "-module-store", "spain=/absolute/path/to/national-store"
      ]
    }
  }
}
```

The server verifies the lock before discovery and checks the executable digest again for every call. Built-in pack readers recheck the selected bytes before using them. A modified pack leads to a startup error or `pack_changed` in a running session. Without a lock, it records the digest at startup. A changed binary, duplicate name, tool collision, unknown store mapping or incompatible protocol fails closed. Restart with different flags to attach or detach providers. Omitting both module flags restores a standalone host. The server process never accepts an executable or a path override from tool arguments.

## Provider contract

A provider is a trusted executable in any language. It can live outside this repository. Implement these two invocations.

1. `/absolute/provider schemas` writes one JSON [manifest](../internal/module/provider.go) on stdout. Example below.
2. `/absolute/provider -store DIR TOOL` reads one JSON argument object from stdin until EOF. Write one JSON object matching the declared output schema on stdout and exit zero. On a domain error, exit 1 with a short `{"code":"missing_file","message":"Input unavailable"}` on stderr. Do not send raw source rows or paths in errors.

```json
{
  "protocol": "civic-module/v1",
  "name": "example",
  "version": "1.0.0",
  "tools": [{
    "name": "example_status",
    "description": "Describe this offline example.",
    "inputSchema": {"type": "object", "properties": {}, "additionalProperties": false},
    "outputSchema": {
      "type": "object", "properties": {"status": {"type": "string"}},
      "required": ["status"], "additionalProperties": false
    }
  }]
}
```

Use lowercase identifiers of 1–63 characters starting with a letter. Digits and underscores are permitted after the first character. Provide self-contained JSON schemas for objects. Online acquisition and operator command names are reserved. [Built-in provider examples](../cmd/civic-barcelona/main.go) use the Go helper to produce both descriptors and typed handlers.

Providers may opt into the startup settings in [the Go helper](../internal/module/metadata.go) with `capabilities.packs` or `capabilities.host`. The host first discovers the schema. Pack-aware providers then validate the selected files in a second discovery pass, which must return the same manifest. During a call the dedicated `CIVIC_PROVIDER_RUNTIME` environment entry carries only the negotiated local settings, with a 64 KiB limit. It includes pinned files for pack readers and the effective same-store tool names and fingerprints for host-aware providers. Existing v1 providers without capabilities receive the original environment. The client cannot set these values.

The host accepts 24 providers, 64 tools per provider and 128 external tools combined. It enforces 4 KiB per request, 2 MiB per response or manifest and 8 MiB for all manifests. Discovery has a 15-second timeout per provider. Each call starts a separate process with a five-minute deadline. The server admits two concurrent calls. Per-call startup and executable hashing cost time.

**Trust boundary.** Modules run with the operator's OS permissions. A separate process and a clean environment do not sandbox code or prevent network access by a third-party executable. Use only reviewed, read-only providers, protect their directories and use OS isolation where needed. Locks detect changes but cannot protect a directory controlled by an attacker.

## Verification

Run `go test -count=1 ./internal/module ./internal/core/tables` and `go test -count=1 -run '^TestUniversal' ./integration`. The tests check dependencies and embedded data, all 29 moved contracts, single and combined providers, altered locks, failed lookups, private table rejection and CLI versus MCP output. Set `CIVIC_UNIVERSAL_BIN` to a prebuilt directory with both hosts and all 20 providers, or let the tests build them.

The optional [domain replay](../integration/domains_real_test.go) uses `CIVIC_UNIVERSAL_AUDIT` for the private audit root, its sibling `bin/0.32.0` for the comparison CLI and `CIVIC_DOMAIN_STORE` for the April observation cache. The older regional tests use `bin/0.31.0`. Set `CIVIC_DOMAIN_APRIL` to a separate April 2024 development directory with a `dataset.json` receipt and `research-store/` to check the panel reader. No test needs an experiment package for this check.

The [metadata replay](../integration/metadata_test.go) checks the nine former Extended contracts against 0.33.0 and exercises in-session file changes, mixed roots, single-city selection and lock behavior. The optional real replay uses the same audit and observation environment variables.
