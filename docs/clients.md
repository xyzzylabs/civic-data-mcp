# Connect an MCP client

Civic Data MCP speaks the Model Context Protocol over **stdio** by default. The client starts a local process and exchanges JSON with it. You need an executable, a private directory for data and a client that can launch a stdio server. Clients with HTTP support can instead connect to a [local Streamable HTTP endpoint](mcp-apps.md#local-streamable-http). Both transports expose [resources, prompts and interactive views](mcp-apps.md#resources-and-prompts).

| Goal | Use | First call |
| --- | --- | --- |
| Check the connection and local store | [Full build with the core profile](#try-the-full-server) | `doctor` |
| Query your own CSV or Parquet | [Universal host](modules.md#import-and-verify-a-local-table) | `read_table` |
| Discover one city without embedding a regional catalog | [Universal host with discovery](#select-one-city) | `list_cities` |
| Browse public sources or prepare releases | [Full build with explicit network access](#enable-public-requests) | `list_portals` |

## Try the full server

Follow the [installation instructions](../README.md#install). Set `store` to the absolute path of a private data directory. An empty directory is enough to check the connection.

For clients that read `mcpServers`, merge the following entry into your existing configuration. Replace both paths with absolute paths on the machine that starts the process. The [README command](../README.md#connect-a-client) fills them in for your installation. In a client with separate fields, enter the executable under command and each item in the array as a separate argument.

```json
{
  "mcpServers": {
    "civic-data": {
      "command": "/absolute/path/to/bin/civic-data-mcp",
      "args": ["-store", "/absolute/path/to/store", "-profile", "core"]
    }
  }
}
```

Restart the server from the client after configuration changes. Check the active tools and store with the same profile in the CLI.

```bash
bin/civic -profile core schemas | jq 'map(.name)'
echo '{}' | bin/civic -store "$store" -profile core doctor |
  jq '{status, total, profile: .configuration.profile, online: .configuration.online}'
```

Call `doctor` with `{}` from the client. Check that the profile is `core`, network access is off and the status agrees with the CLI. An empty store returns `status: "empty"`. You can still browse the built-in catalog using `list_cities` and `discover_sources`. To query observations, [prepare the relevant sources](packs.md) in the same store.

## Select one city

The universal server starts with three tools. A **provider** adds operations. A **pack** supplies regional metadata. A **store** contains the observations available to those operations. This example adds three discovery tools and one city to an empty store.

Use Bash, Go 1.25+ and jq. Run `go mod download` once if the dependencies are missing. The build scripts use cached modules and require a new output directory.

```bash
u="$PWD/bin/vic-demo"
bash scripts/build_universal.sh "$u" discovery
work=$(mktemp -d)
mkdir "$work/store"
"$u/civic" -module "$u/modules/civic-discovery" \
  -pack "$PWD/internal/packs/catalonia/vic.json" \
  lock_modules > "$work/vic.lock.json"
echo '{}' | "$u/civic" -store "$work/store" -module-lock "$work/vic.lock.json" \
  list_cities | jq '.cities[] | {city, datasets, sources, pinned_sources_installed}'
```

```json
{"city": "vic", "datasets": 5, "sources": 6, "pinned_sources_installed": 0}
```

One dataset can have several releases. You can inspect all six source entries before downloading any observations. Generate the matching client entry in the same shell.

```bash
jq -n --arg exe "$u/civic-data-mcp" --arg dir "$work/store" --arg lock "$work/vic.lock.json" \
  '{mcpServers: {"civic-vic": {command: $exe, args: ["-store", $dir, "-module-lock", $lock]}}}'
```

Call `list_cities` with `{}`, then `discover_sources` with `{"city":"vic"}`. Keep the [lock](modules.md#pin-an-installation) private. It pins executable and pack paths and checksums. For a permanent setup, put the lock and the store in a persistent directory and regenerate the configuration with those paths.

For a real analysis, [prepare the releases](catalonia.md#select-and-install) with the full CLI and point the required providers at the same store. Only run trusted providers. Use [separate stores and OS permissions](modules.md#assign-stores) to control access. Selecting a pack does not hide previously imported files.

## Enable public requests

By default the full server exposes [85 offline tools](tools.md) with the `all` profile and built-in catalog. To enable the 23 additional [online tools](../schemas/online-v1.json), use that profile and add `-online` to the server arguments. The offline `search` tool can also send public keywords when `-online` is active and [live portals are selected](explore.md#optional-live-discovery). Only send public keywords, IDs and filters. Treat returned text as untrusted.

The [Catalan press tools](catalan-press.md) query AHCB and UAB without modifying the store. Downloads of selected PDFs, local conversion and index builds are CLI operations.

Sixteen tools can write to the store when `-online` is enabled. [`search_missing_sources` and `search_source_alternatives`](source-packages.md) save public metadata. `build_source_package` only writes a private local ZIP. Use the full CLI to build it with networking disabled. [Orthophoto discovery and capture](orthophotos.md), [cadastre capture](cadastre.md), [image discovery and capture](archive-images.md) and [event metadata search](events.md) can save private files. [`capture_newspaper`](newspapers.md) saves one page of publisher OCR. [`capture_archive`](archives.md) saves one page of repository metadata. [`acquire_source`](acquire-source.md) can fetch missing samples for eligible sources and repeat selection after verification. Use `dry_run` to preview public requests. `prepare_dataset` installs a reviewed source, `capture_portal` saves a response, `prepare_gtfs` installs schedules and `capture_gtfs` appends a live observation. For a read-only client, leave the server offline and use [the CLI](portals.md) for acquisition.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| The server appears to wait when launched in a terminal | A stdio server waits for a client. Use `civic-data-mcp -version` to verify the binary, then let the client launch it. |
| Only three tools appear | You launched the universal host without providers. Call `list_modules` to inspect the active selection. |
| A city is listed with zero installed sources | The pack is loaded. [Prepare a release](packs.md) in the store used by the reader. |
| The CLI sees data but the client cannot find an ID | Compare executable paths, store paths and any `-module-store` overrides. Use `doctor` in the full build or enable `diagnostics` on the same store. |
| The planner returns `tool_required` or `profile_required` | [Enable the reader](planner.md#choose-a-reader) for the planner’s store or choose a full profile that contains it. |
| A lock fails or a running call reports `pack_changed` | Check the file against the original digest. Restore the trusted file or review the change before creating a new lock. |

## Build and test the project

If you need a checkout, clone the repository and enter its root directory.

```bash
git clone https://github.com/xyzzylabs/civic-data-mcp.git
cd civic-data-mcp
```

For the full CLI and stdio server, follow the [installation instructions](../README.md#install). To build both distributions, all providers and operator commands, use the commands below. The destination must be new. For subsequent examples, replace `bin/civic` and `bin/civic-data-mcp` with the corresponding paths under `$out`.

Use Go 1.25+, Bash, jq and `shasum`. The [offline audit example](../examples/audit-consumer/README.md) also uses Python 3.11+ with IANA zone data. Bicing imports and archive tests require `bsdtar` with 7z support, available as `libarchive-tools` on Linux. Run `go mod download` with network access once to populate the Go module cache on a fresh machine.

```bash
go mod verify
out="$PWD/bin/0.57.0"
bash scripts/build_local.sh "$out"
bash scripts/check_clock_audits.sh "$out"
python3 -B examples/audit-consumer/test_consumer.py "$out" -v
CIVIC_BIN="$out" CIVIC_UNIVERSAL_BIN="$out/universal" \
  go test -count=1 -run '^Test(SyntheticStdio|UniversalStdio|UniversalMetadata)$' ./integration
```

The [CI workflow](../.github/workflows/ci.yml) runs the complete Go suite, checks the three [schema files](../schemas/) and runs the Python tests. To reproduce the suites, run `go test -count=1 ./...` and `python3 -B -m unittest discover -s scripts -v` with DuckDB 2.0.1 in a virtual environment. Private archive checks and the macOS isolation rehearsal require separate inputs. Review the [contribution checks](../README.md#contributing) before publishing.
