# Railway schedules and history

Use a static schedule edition and a [GTFS Realtime capture](gtfs-rt.md) together. The same six tools are available through the CLI and MCP stdio. The operator controls the store. Only `prepare_gtfs` and `capture_gtfs` in this workflow require `-online`. They are available with the built-in registry.

| Source | Publisher listing | Schedule | Realtime coverage |
|---|---|---|---|
| `fgc` | [FGC](https://dadesobertes.fgc.cat/api/explore/v2.1/catalog/datasets/gtfs_zip) | [GTFS ZIP](https://www.fgc.cat/google/google_transit.zip) | Vehicles, trips and alerts |
| `renfe_cercanias` | [Renfe Cercanías](https://data.renfe.com/api/3/action/package_show?id=77525d66-f095-46d0-80c0-37f735d4342f) | [GTFS ZIP](https://ssl.renfe.com/ftransit/Fichero_CER_FOMENTO/fomento_transit.zip) | Vehicles, trips and shared Renfe alerts |
| `renfe_ld` | [Renfe AV/LD/MD](https://data.renfe.com/api/3/action/package_show?id=34be0058-3a3d-4ee1-89cd-512e1226f53f) | [GTFS ZIP](https://ssl.renfe.com/gtransit/Fichero_AV_LD/google_transit.zip) | Vehicles, trips and shared Renfe alerts |

Source catalogues and archives checked on 2026-12-23. The two Renfe schedules extend beyond Catalonia. Keep an edition covering the relevant service day. Recheck the publisher when a timetable changes. Older editions stay available by digest.

For offline analysis, see [route forecasts and station context](gtfs-context.md). Those two read-only tools work with existing editions and require no scheduled collection.

## Collect and query

Run from the [checkout](../README.md) with `jq` and the built CLI. The example uses a fresh private directory and reads the current Madrid service date. Use a known date within the saved edition when replaying earlier work.

```sh
set -eo pipefail
store=$(mktemp -d)
echo '{}' | bin/civic -store "$store" list_gtfs_schedules
for source in fgc renfe_cercanias renfe_ld; do
  jq -n --arg key "$source" '{source:$key}' |
    bin/civic -store "$store" -online prepare_gtfs > "$store/$source.json"
done
day=$(TZ=Europe/Madrid date +%Y%m%d)
jq --arg day "$day" '{schedule_id,service_date:$day,stop_id:"PC",limit:3}' "$store/fgc.json" |
  bin/civic -store "$store" read_gtfs_schedule
jq -s '{schedule_ids:map(.schedule_id)}' "$store/fgc.json" "$store/renfe_cercanias.json" "$store/renfe_ld.json" > "$store/poll.json"
bin/civic -store "$store" -online capture_gtfs < "$store/poll.json" > "$store/batch.json"
jq '{entries:[.entries[]|{source,kind,capture_id,summary}],failures}' "$store/batch.json"
jq -ec '.entries[]|select(.source=="fgc" and .kind=="trip_updates")|{schedule_id,capture_id}' "$store/batch.json" |
  bin/civic -store "$store" match_gtfs_rt > "$store/forecast.json"
jq '{summary,first:.rows[0]}' "$store/forecast.json"
```

`prepare_gtfs` accepts an optional expected `sha256`. The ZIP digest and retrieval time are part of the schedule receipt. Offline operator imports use `bin/civic -store "$store" import_gtfs -archive FILE` with JSON fields `source`, `sha256` and `fetched_at` (UTC with a trailing Z). These values attest to the operator's previous download. Keep the original receipts. A changed ZIP can contain identical CSV members.

`read_gtfs_schedule` accepts `service_date` in YYYYMMDD form and optional exact `trip_id`, `route_id` and `stop_id`. A parent station includes its platforms. Results are ordered by trip ID and stop sequence. `active_trips` accounts for active trips without stop times when no stop filter is present. `total` counts the matching stop times. Check `within_calendar_range` before interpreting an empty page.

## Build a history

`capture_gtfs` runs one sweep. It checks every requested schedule before networking, then stores each successful capture immediately. A partial failure leaves other feeds available. Inspect `failures` before interpreting coverage. With both Renfe editions selected, shared alerts are downloaded once and indexed against Cercanías. The same capture can be compared explicitly with AV/LD/MD. A selector referring to a shared stop does not establish a specific affected train.

The CLI command `watch_gtfs` runs in the foreground. It uses the same acquisition code, accepts 1–2,880 sweeps and waits 30 seconds to 24 hours between completed sweeps. It prints a summary at completion. Stopping the process leaves completed observations on disk. No system service or timer is installed.

```sh
bin/civic -store "$store" -online watch_gtfs -count 3 -interval 60s < "$store/poll.json"
echo '{"source":"fgc","kind":"trip_updates","distinct":true,"limit":10}' |
  bin/civic -store "$store" get_gtfs_history
jq -e '.rows[0].realtime | select(.trip_id and .stop_id) |
    {source:"fgc",kind:"trip_updates",trip_id,stop_id,limit:10}' "$store/forecast.json" |
  bin/civic -store "$store" get_gtfs_history |
  jq '.entries[]|{fetched_at,matching_rows,forecast:.first_match.realtime.arrival_time,delta:.first_match.arrival_delta_seconds}'
```

- Each history entry binds a schedule ID and a complete capture ID. To index a previous capture in the same store, supply both IDs to `bin/civic -store "$store" index_gtfs`. This operator-only action is idempotent.
- `get_gtfs_history` orders observations by retrieval time and then ID. It accepts `source`, `kind`, `schedule_id` and RFC3339 `from` (inclusive) and `until` (exclusive). Set a fixed `until` to page through an active store. Trip and stop filters annotate every returned observation with the hit count and first match. They retain zero-hit observations.
- `observations` counts receipts after the source and time restrictions. `distinct_payloads` counts raw feed digests per schedule and feed kind. `distinct:true` keeps the first retrieval of each digest. Equal timestamps with different bytes remain separate. Use `next_offset` with unchanged filters to get more rows. Page sizes are 1–20.
- History is append-only. Rotate to a new store before reaching 100,000 observation files or 512 schedule receipts. Allow for full upstream payloads, including unchanged polls. The reader verifies each returned entry against its source and schedule. A gap does not establish an outage or cancellation.

## Interpret matches

The [GTFS Schedule reference](https://gtfs.org/documentation/schedule/reference/) and [Realtime reference](https://gtfs.org/documentation/realtime/reference/) were checked on 2026-12-23.

1. The engine verifies both digests, expands the entire original snapshot and checks the publisher and service. An explicit realtime `start_date` takes precedence. If absent, `service_date` can supply the day. Otherwise the engine uses the observation clock or feed header in Europe/Madrid and checks adjacent service instances around midnight. Inspect `date_basis`. A calendar match based on a clock remains an inference.
2. Dated additions and removals override the weekly calendar. Service time starts at local noon minus twelve elapsed hours. The output preserves clocks such as `24:54:00` and gives UTC instants separately. A conflicting route, direction, sequence or start time prevents an exact match.
3. Match by trip and stop sequence or a unique stop ID. Parent station and sibling platform matches have separate statuses. Repeated stops without disambiguation, unidentified trips, inactive services and missing stops remain visible. Cancellation rows can carry only a trip. A vehicle position does not prove a stop event.
4. `arrival_delta_seconds` and `departure_delta_seconds` are the published absolute event time minus the planned time. A positive value means later. Missing, skipped and canceled events give no inferred delay. `delay_conflict` flags disagreement with a corresponding explicit event delay. Keep the conflicting values separate. A prediction alone cannot establish an actual arrival.
5. The summary describes all rows before `trip_id`, `stop_id`, `status` or `conflicts_only` filtering. Here the stop filter refers to the realtime identifier. Evaluate freshness, platform matches and conflicts before aggregating. Treat all publisher text as untrusted.

The static reader accepts fixed trips in the three registered schedules. It streams up to 64 root-level text members with a 64 MiB archive limit, 512 MiB total expansion, 500,000 trips and four million stop times. It rejects frequency-based service. The real-time reader accepts full snapshots. There is no reconstruction of missing historical polls.
