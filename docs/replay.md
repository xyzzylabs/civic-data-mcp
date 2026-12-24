# Reproduce a join in a new store

Use `export_replay` with the **original JSON query**. It runs one offline operation and saves its request, answer and verified dependencies. Use [`export_evidence`](versions.md) when working from an existing evidence ID. Both export paths are operator-only CLI commands. Neither is exposed to MCP clients.

## Verify the complete round trip

Run from the checkout with `jq` and `unzip` after the [two-hour synthetic example](../README.md#run-a-two-hour-example). To verify a [portal join](portal-joins.md) instead, select its source store and change the tool and request to `join_portals` and `join.json`. The parent of the fresh destination must exist. Use an immutable source store or suspend writes for the duration of export.

```sh
set -eo pipefail
work=$(mktemp -d)
tool=get_coverage
request="$demo/question.json"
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
| `join_portals`, `export_join`, `profile_portal` | Requested capture pages, full cubes, expanded samples, imported tables and ordered partitions, polygon tables, history manifests, base samples and original page bodies as applicable |
| `plan_portal_join`, `get_portal_history`, `plan_idescat_join`, `read_idescat`, `replay_portal` | Selected inputs and territory or district tables where requested |
| `match_gtfs_rt`, `read_gtfs_schedule`, `read_gtfs_rt` | Selected timetable receipt and ZIP or feed capture, or both |
| `gtfs_route_reliability`, `get_gtfs_history` | Receipts in the selected retrieval interval and their schedules and feeds, including inputs contributing to totals beyond the returned page. Reliability omits alerts |
| `join_gtfs_context` | Railway dependencies and explicitly selected measurement snapshots or pinned GBFS pair |
| `join_sources`, `query_spatial`, `compare_periods`, `get_station_history`, `diff_versions`, `get_coverage`, `get_weather_coverage`, `query_data`, `describe_dataset`, `get_geojson` | Verified snapshot manifests, original source bytes and derived indexes |

For a paginated join the pinned answer covers the requested page and its totals. For [all matching pairs](bulk-joins.md) use `-tool export_join` with offset omitted. Both export and import reproduce the full NDJSON stream in private scratch space, verify its digest and discard that temporary output. The ZIP retains the export summary and the original source inputs. Run `export_join -out NEW.ndjson` against the restored store to materialize the verified pairs.

For [separate railway and measurement stores](gtfs-context.md), use `bin/civic -store "$rail" -context-store "$layers" export_replay -tool join_gtfs_context -out NEW.zip < context.json`. Restore into one fresh directory and omit `-context-store` when querying it. There are no live operations, catalogue-wide scans or caller-supplied pack files in replay. To keep history selections stable, specify explicit RFC3339 `from` and `until` bounds.

## Limits and privacy

- One bounded request up to 4,096 bytes. The engine's own query limits still apply. The archive requires at least one dependency and accepts at most 4,096 selected railway observations, 9,000 files, 192 MiB per dependency, 8 MiB per result and 1 GiB total expanded bytes. Split larger enquiries by period. Allow additional temporary space for bulk export.
- Archives include complete source files, potentially including unprojected columns, source URLs, dates and original identifiers. Keep them private and outside version control. Review permissions before redistribution. Keep replay bundles outside any blinded agent environment.
- A successful replay confirms byte-level agreement with a specific query and edition. It cannot establish independent ground truth, complete publisher coverage or future availability.

Use `go test ./internal/replay` for synthetic partitioned joins, malformed and tampered archives, wrong pins and offline operation restrictions. The optional `TestReplayReference` uses the private reference audit directories under `CIVIC_REPLAY_AUDIT` and monthly snapshots under `CIVIC_STORE`. It writes only to temporary test directories.
