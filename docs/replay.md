# Verify a saved query in a new store

This optional CLI workflow lets another operator check a result using the same files, even if the publisher has since updated or removed them. Ordinary CLI and MCP queries do not require an archive.

For a result that already has an `evidence_id`, [look up its evidence](versions.md) in the original store. To repeat a [supported operation](#operation-coverage) in a different store, `export_replay` bundles the request, answer and verified inputs. The bundle can contain entire source files. Review [privacy and size limits](#limits-and-privacy) before sharing.

## Verify the complete round trip

Use the full CLI, Bash, `jq` and `unzip`. Set `store` to the original store, `tool` to the operation name and `request` to the path of the original JSON arguments. Keep the store unchanged during export.

```bash
set -eo pipefail
: "${store:?Set store to the original store directory}"
: "${tool:?Set tool to a supported operation}"
: "${request:?Set request to the original JSON request file}"
work=$(mktemp -d)
bin/civic -store "$store" export_replay -tool "$tool" \
  -out "$work/query.zip" < "$request" > "$work/receipt.json"
pin=$(jq -er .archive_sha256 "$work/receipt.json")
bin/civic -store "$work/restored" import_replay \
  -archive "$work/query.zip" -sha256 "$pin" > "$work/check.json"
cmp "$work/receipt.json" "$work/check.json"
unzip -p "$work/query.zip" request.json |
  bin/civic -store "$work/restored" "$tool" |
  jq -S . > "$work/actual.json"
unzip -p "$work/query.zip" result.json | jq -S . | cmp - "$work/actual.json"
```

Preserve the expected archive SHA-256 separately through a trusted channel, together with the exact code revision or build digest. The receipt pins the application version, exact request bytes and the complete JSON response encoded by Go before the CLI appends a newline. A tool-specific `result_sha256` inside the answer can have a different scope. The comparison using `jq` above is a readability check. The importer already compared the original response bytes.

Import verifies the detached archive pin before reading the ZIP. It checks every input digest and re-executes the original operation in a private temporary directory with only the included inputs. The result and the exact sorted dependency list must agree. On success it installs that directory at the new store path. Archive files and existing stores are never overwritten. Version changes, missing or additional files, unsupported operations, changed source bytes and differing results stop the import.

## Operation coverage

| Operations | Included inputs |
|---|---|
| `read_mobility_flows` | Flow index, complete or prefix gzip, census crosswalk, names and day-specific district exclusions |
| `read_traffic` | Monthly traffic snapshot, field dictionary and TRAMS geometry where applicable |
| `read_mobility_gauges` | Annual inventory and profile snapshots |
| `join_portals`, `export_join`, `profile_portal` | Requested capture pages, full cubes, expanded samples, imported tables and ordered partitions, local pack snapshots, polygon tables, history manifests, base samples and original page bodies as applicable |
| `plan_portal_join`, `get_portal_history`, `plan_idescat_join`, `read_idescat`, `replay_portal` | Selected inputs and territory or district tables where requested |
| `match_gtfs_rt`, `read_gtfs_schedule`, `read_gtfs_rt` | Selected timetable receipt and ZIP or feed capture, or both |
| `gtfs_route_reliability`, `get_gtfs_history` | Receipts in the selected retrieval interval and their schedules and feeds, including inputs contributing to totals beyond the returned page. Reliability omits alerts |
| `join_gtfs_context` | Railway dependencies and explicitly selected measurement snapshots or pinned GBFS pair |
| `join_sources`, `query_spatial`, `compare_periods`, `get_station_history`, `diff_versions`, `get_coverage`, `get_weather_coverage`, `query_data`, `describe_dataset`, `get_geojson` | Verified snapshot manifests, original source bytes and derived indexes |

For a paginated join the pinned answer covers the requested page and its totals. For [all matching pairs](bulk-joins.md) use `-tool export_join` with offset omitted. Both export and import reproduce the full NDJSON stream in private scratch space, verify its digest and discard that temporary output. The ZIP retains the export summary and the original source inputs. Run `export_join -out NEW.ndjson` against the restored store to materialize the verified pairs.

For [separate railway and measurement stores](gtfs-context.md), use `bin/civic -store "$rail" -context-store "$layers" export_replay -tool join_gtfs_context -out NEW.zip < context.json`. Restore into one fresh directory and omit `-context-store` when querying it. There are no live operations, catalogue-wide scans or caller-supplied pack files in replay. To keep history selections stable, specify explicit RFC3339 `from` and `until` bounds.

A local operator pack is needed only for initial import. Use `snapshot_id` for the installed pack table in `profile_portal` or on either side of `join_portals`. Omit `-pack` when exporting or restoring the replay. The archived table manifest retains the imported profile.

## Mobility replay

Select the original reader and query. The [mobility example](mobility.md) uses a private store containing the relevant imports. This example verifies the TRAMS month, dictionary and geometry with a fresh server-independent lookup.

```sh
set -eo pipefail
work=$(mktemp -d)
bin/civic -store "$STORE" export_replay -tool read_traffic -out "$work/road.zip" \
  < examples/traffic/segment.json > "$work/receipt.json"
bin/civic -store "$work/fresh" import_replay -archive "$work/road.zip" \
  -sha256 "$(jq -er .archive_sha256 "$work/receipt.json")" > "$work/restored.json"
cmp "$work/receipt.json" "$work/restored.json"
unzip -p "$work/road.zip" result.json | jq -e '{evidence_id}' |
  bin/civic -store "$work/fresh" get_evidence | jq '.traffic.summary'
```

Use `read_mobility_gauges` with `examples/gauges/circle.json` or `read_mobility_flows` with `examples/flows/full-pair.json` for the other readers. The latter requires the complete 1 April 2024 import. Flow restoration recomputes **all** cells from the raw inputs and verifies the rebuilt index digest before installation. A prefix remains a prefix. A selector covering just one pair still transfers every original input, including the national trip archive when working with a full day.

Set `CIVIC_BIN` to an absolute directory of matching binaries and `CIVIC_MOBILITY_STORE` and/or `CIVIC_MITMS_DAY_STORE` to the corresponding private stores to run `go test -count=1 ./integration -run TestMobilityEvidenceStdioReplay`. The test restores each archive to a clean store, starts a new stdio server and compares CLI, structured MCP and text output.

## Limits and privacy

- One bounded request up to 4,096 bytes. The engine's own query limits still apply. The archive requires at least one dependency and accepts at most 4,096 selected railway observations, 9,000 files, 192 MiB per dependency (up to 320 MiB for a complete MITMS trips gzip only), 8 MiB per result and 1 GiB total expanded bytes. Split larger enquiries by period. Allow additional temporary space for bulk export.
- Archives include complete source files, potentially including unprojected columns, source URLs, dates and original identifiers. Keep them private and outside version control. Review permissions before redistribution. Keep replay bundles outside any blinded agent environment.
- A successful replay confirms byte-level agreement with a specific query and edition. It cannot establish independent ground truth, complete publisher coverage or future availability.

Use `go test ./internal/replay` for synthetic partitioned joins, malformed and tampered archives, wrong pins and offline operation restrictions. The optional `TestReplayReference` uses the private reference audit directories under `CIVIC_REPLAY_AUDIT` and monthly snapshots under `CIVIC_STORE`. It writes only to temporary test directories.
