# FGC and Renfe in real time

The [portal tools](portals.md) read eight GTFS Realtime feeds on demand. A single capture retains the original response bytes and retrieval times. Use the same JSON arguments with the CLI and MCP stdio. Only live operations require `-online`. For planned stops, schedule comparisons and explicit multi-poll collection see [railway schedules and history](gtfs-rail.md).

| Portal | Service | Dataset aliases | Formats |
|---|---|---|---|
| `fgc` | FGC | `vehicle_positions`, `trip_updates`, `alerts` | Protobuf |
| `renfe` | Cercanías | `vehicle_positions`, `trip_updates` | Protobuf and JSON |
| `renfe` | Renfe notices | `alerts` | Protobuf and JSON |
| `renfe` | AV/LD/MD | `vehicle_positions_LD`, `trip_updates_LD` | Protobuf and JSON |

## Capture once and page offline

Run from the [checkout](../README.md) with `jq` and the built CLI. The example saves a small page and reads the first two vehicle records again with a different projection. Repeat `read_gtfs_rt` with the returned `next_offset` and the same filters to traverse that snapshot.

```sh
set -eo pipefail
store=$(mktemp -d)
echo '{}' | bin/civic -store "$store" list_gtfs_rt > "$store/feeds.json"
jq '.feeds[] | {portal,service,alias,dataset_id,resource_id,json_resource_id}' "$store/feeds.json"

echo '{"portal":"fgc","dataset_id":"vehicle_positions","limit":1}' |
  bin/civic -store "$store" -online capture_portal > "$store/vehicles.json"
jq '{capture_id,realtime,sources}' "$store/vehicles.json"

jq '{capture_id,columns:["entity_index","vehicle_id","timestamp","stop_id","latitude","longitude"],limit:2}' "$store/vehicles.json" |
  bin/civic -store "$store" read_gtfs_rt |
  jq '{rows,total,next_offset,realtime}'
jq '{capture_id}' "$store/vehicles.json" |
  bin/civic -store "$store" replay_portal | cmp - "$store/vehicles.json"
```

`query_portal` makes a fresh, unsaved request. `describe_portal_dataset` accepts the directory's `portal`, `dataset_id` and `resource_id` for field discovery. A query or capture defaults to Protobuf. For Renfe JSON, pass the matching `json_resource_id` as `resource_id`. The following example retains cancellations even when there are no stop updates.

```sh
jq '.feeds[] | select(.portal=="renfe" and .alias=="trip_updates") |
    {portal,dataset_id,resource_id:.json_resource_id,
     filters:{schedule_relationship:"CANCELED"},
     columns:["entity_index","trip_id","stop_id","schedule_relationship"]}' "$store/feeds.json" |
  bin/civic -store "$store" -online query_portal |
  jq '{realtime,total,rows}'
```

`replay_portal` checks the capture digest, source receipts and reconstructed answer. `read_gtfs_rt` performs those checks and then applies a new query to the entire saved feed. Its `filters`, `columns`, `offset` and `limit` replace the original selection. The result references `realtime.source_capture_id`. A derived page has no new capture ID. Keep stores private since filters and projections leave the full source in the capture.

## Interpret the results

- `realtime.entities` counts publisher entries. `realtime.rows` counts their expanded rows across the full feed. `total` counts rows matching the current filters before pagination. Use `entity_index` within a snapshot because Renfe can repeat `entity_id`. The duplicate count records occurrences beyond the first.
- Vehicle positions yield one row per vehicle entity. Check `vehicles_without_position` before mapping. Trip updates yield one row per stop update or one row when there are no stops. Preserve `stop_update_index`, skipped stops and cancellations. A missing delay is unknown. A service day and its start time are GTFS labels, potentially beyond 24 hours.
- Alerts yield one row per informed selector or one unscoped row. Repeated language tags and the original order of translations are preserved. Inspect `active_periods` for validity. A trip's `start_date` alone cannot establish alert activity. Treat publisher text and URLs as untrusted data.
- `feed_age_seconds` compares the feed header with `fetched_at` in UTC. Replay keeps this comparison fixed. The thresholds are 90 seconds for positions and trips and 600 seconds for alerts, based on the [GTFS recommendations](https://gtfs.org/documentation/realtime/realtime-best-practices/). The header check is a diagnostic. Check `timestamp` and the stale, future and missing observation counters separately. Scheduled or predicted arrivals can lie in the future.
- The [combined catalogue](portal-directory.md) indexes one selected capture per dataset. [Profiles and joins](portal-joins.md) operate on the saved page. Choose the observation or event clock explicitly. Renfe serves areas beyond Catalonia and the regional join bounds exclude many valid Spanish coordinates. Use [match_gtfs_rt](gtfs-rail.md) with a static timetable to compare every row in the original message.

## Provenance and limits

The [FGC positions](https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/vehicle-positions-gtfs_realtime/records?limit=5&offset=0), [trip updates](https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/trip-updates-gtfs_realtime/records?limit=5&offset=0) and [alerts](https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/alerts-gtfs_realtime/records?limit=5&offset=0) each publish one file link. The adapter verifies its name, ID, format and exact dataset path. Use the native dataset ID as `resource_id` to read only the original file record. Old file-only captures still replay. The [Renfe catalogue](https://data.renfe.com/api/3/action/package_search?rows=1000&sort=name%20asc) identifies the registered packages and resources on `gtfsrt.renfe.com`. Dynamic files and FGC pointers bypass the normal response cache. FGC sometimes prepends PHP warnings to trip updates. The decoder accepts only the recognized warning prefix, bounds it to 32 lines and 8 KiB and validates the remaining Protobuf. The receipt includes `publisher_warnings` and `warning_prefix_bytes` when present. Source hashes cover the unmodified response. Check the original publisher terms before reuse.

The decoder supports full [GTFS Realtime](https://gtfs.org/documentation/realtime/reference/) messages in versions 1.0 and 2.0 using the [Go bindings](https://gtfs.org/documentation/realtime/language-bindings/golang/). Differential feeds require a baseline and are rejected. The decoder limits each message to 2 MiB, 10,000 entities and 50,000 expanded rows. Select up to 20 rows, 12 columns and six exact scalar filters per page. All links on this page were checked on 2026-12-23.

## Verification

The local check on 2026-12-23 covered all eight Protobuf feeds and five JSON alternatives. The eight Protobuf snapshots retrieved from 19:26:43 to 19:27:03 UTC contained 3,103 expanded rows. The AV/LD/MD positions feed had a header 3,604 seconds behind retrieval and no individual observation times. This discrepancy was preserved. Separate reference downloads were checked with `protoc` and the five simultaneous Renfe encoding pairs agreed row by row.

```sh
go test -race -count=1 ./internal/portals -run TestRT
CIVIC_GTFS_LIVE=1 go test -count=1 -v ./integration -run '^TestGTFSRTLive$'
# Optional private fixtures and stores from the operator run
CIVIC_GTFS_AUDIT="$PWD/.local/gtfs-rt" go test -count=1 ./internal/portals ./integration \
  -run 'TestRTIndependentSamples|TestRTAllSavedPages|TestGTFSRTOffline'
```
