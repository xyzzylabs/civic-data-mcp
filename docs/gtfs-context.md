# Route forecasts and station context

Both tools run offline against [verified railway editions](gtfs-rail.md). The CLI and MCP stdio use the same request objects and code. Neither tool starts a collector.

A timetable answers planned service questions. A single [GTFS Realtime feed](gtfs-rt.md) describes the publisher's latest report. For a retrospective query, first look for archived reports covering the required times, places and fields. Tracking revisions requires multiple reports. Establishing punctuality requires actual arrival records with known semantics. A forecast or a vehicle marked `STOPPED_AT` alone cannot provide those times. See the [GTFS Realtime reference](https://gtfs.org/documentation/realtime/reference/) and [best practices](https://gtfs.org/documentation/realtime/realtime-best-practices/) checked on 2026-12-23.

## Compare published forecasts with the timetable

Run from the project directory. The examples below use the December 2026 reference store if present. Set `rail` to another operator store and choose an edition and interval covered by its history when replaying different inputs. Private snapshots are separate from the source distribution.

```sh
rail=.local/gtfs-rail/store
fgc=$(echo '{}' | bin/civic -store "$rail" list_gtfs_schedules |
  jq -er '[.schedules[] | select(.publisher.source=="fgc")][0].schedule_id')
jq -n --arg id "$fgc" '{schedule_id:$id,threshold_seconds:300,
  from:"2026-12-23T19:26:00Z",until:"2026-12-23T19:57:00Z",limit:20}' |
  bin/civic -store "$rail" gtfs_route_reliability |
  jq '{service_dates,summary,routes:[.routes[] | select(.observed_trips>0)]}'
```

- Filter by `route_id` within one `schedule_id`. Optional `from` and `until` bound retrieval time in RFC3339, inclusive then exclusive. Limit each query to 4,096 trip and vehicle observations, two million expanded rows and 31 linked service dates. Both tools paginate with `offset` and `limit` (1–20, default 5). Keep filters and the upper bound fixed between pages.
- Each receipt is verified. For each distinct feed payload, evaluate age at the first retrieval in the selected window. Vehicle positions need a measurement timestamp. Trip updates may use a feed header if the entity timestamp is absent. See `header_timed_forecasts`.
- A call is keyed by service date, trip and stop sequence. Compare the latest reported arrival with the planned time only when the prediction was still in the future at retrieval. Exclude stale or future clocks, unresolved calls, conflicting delays, tied incompatible revisions, skips, withdrawals and missing arrivals. `threshold_seconds` is an inclusive absolute tolerance from 1 to 3,600, default 300. An empty denominator returns `null`.
- Scheduled trips span the full linked service dates. Observed trips include cancellations. The cancellation share uses trips with updates. Reported cancellations, skips and stops are distinct reports of those conditions, even when later revisions change the forecast. Gaps leave service unknown.

### Reference check on 2026-12-23

The 53 archived receipts span 19:26:43–19:56:00 UTC. The tool evaluated 39 trip and vehicle receipts, excluding alerts. Counts below cover each publisher service across its full network. Scope and reporting differ, so this short sample cannot rank operators.

| Service | Observed trips / scheduled that day | Within ±300 s / comparable forecasts | Reported cancellations |
|---|---:|---:|---:|
| FGC | 17 / 2,027 | 182 / 185 | 0 |
| Renfe Cercanías | 533 / 4,678 | 543 / 807 | 11 |
| Renfe AV/LD/MD | 272 / 1,550 | Undefined, 374 conflicts | 15 |

Separate Protobuf and timetable checks reproduced the FGC and Cercanías fractions. All 807 Cercanías comparisons relied on header time for freshness. For AV/LD/MD the explicit delay and the time difference disagreed. No correction was inferred.

## Join a site or train event to measurements

`join_gtfs_context` accepts whole hours in Europe/Madrid with the applicable offset and an exclusive end within one monthly edition. The pilot rectangle spans 41.30–41.48° N and 2.05–2.25° E, including parts of neighboring municipalities. Distances are straight-line metres. Inspect `selection.excluded` before interpreting an empty page.

| `mode` | Required in addition to the common fields | Time and coordinates |
|---|---|---|
| `position` | `capture_id` for vehicle positions | Vehicle measurement clock and reported coordinates |
| `forecast` | `capture_id` for trip updates | Predicted arrival and matched stop |
| `scheduled` | `service_date` as YYYYMMDD | Planned arrival and stop on an active trip |
| `station` | `stop_id` | One row per hour at this edition's site, even outside its calendar. No service or historical location claim |

Train modes allow `route_id`, `trip_id` and `stop_id`, including parent stations. Positions and forecasts exclude stale reports unless `include_stale:true`. Unusable clocks remain excluded. Hourly context is retrospective and can include measurements made after the train event. A forecast join uses the predicted event time. It does not reconstruct the information available at forecast issuance.

The following replay requires the exact [April measurement editions](spatial.md) and the FGC reference edition. The optional `-context-store` selects the operator's read-only measurement directory. It defaults to `-store` and is available on both binaries. Clients supply only IDs.

```sh
layers="$HOME/Library/Caches/civic-data-mcp"
jq -n --arg id "$fgc" '{
  schedule_id:$id, mode:"station", stop_id:"PC", radius_m:500,
  start:"2025-04-28T12:00:00+02:00", end:"2025-04-28T13:00:00+02:00",
  weather_station:"X4", weather_radius_m:1000,
  weather_snapshot_id:"e9fe2c7967e29c8ca3f6017d0d2f3349eff94a1d9774b2ee651145721f469970",
  noise_snapshot_id:"a3b9d150c727e6149e17095151f10f21bc500cdc04206e89f29db2f40d063b5c",
  equipment_snapshot_id:"9aa9e45621d51ea4047b5adb8cad0e1db169c520ebe69a688862328155b36e9b",
  status_snapshot_id:"343225091d91849c14784b1f556e81d19e148a448fb5da574e15771df8777a49",
  info_snapshot_id:"8918c9c2b02bdb72c15192ceb7e06c761bb8aad295434f0e253921430e712a8f"
}' | bin/civic -store "$rail" -context-store "$layers" join_gtfs_context |
  jq '{result_sha256,rows}'
```

At Plaça Catalunya the site query agreed with `query_spatial`. Sensor 9186 was 160.3 m away and reported 61.87 dB hourly LAeq. Seventeen fresh Bicing stations reported 184 bikes in total. X4 was 213.3 m away and measured 20.8 °C and 0 mm. The example uses December timetable coordinates for a site comparison only. The timetable does not cover that April service date.

Choose one or more measurement layers.

- Pair noise and equipment IDs. Use an energy edition for hourly LAeq. Pair monthly Bicing status and information IDs for the last fresh inventory per station in the full hour. The inclusive `radius_m` is 1–10,000.
- Pair a weather ID and station. [XEMA metadata](https://analisi.transparenciacatalunya.cat/d/yqwd-vj5e) checked on 2026-12-18 provides D5, X4 and X8 coordinates. These default to the same radius. Set `weather_radius_m` to 1–50,000 to override it. Out-of-range values are omitted with an explicit scope. `dispensari` and `power:barcelona` are named hourly references without a proximity guarantee. Daily weather is unsupported.
- Alternatively, supply `bike_snapshot_id` instead of both monthly Bicing IDs. The operator can import a pinned pair of local [Bicing GBFS 3.0](https://barcelona.publicbikesystem.net/customer/gbfs/v3.0/gbfs.json) files with the following command. The pins file must supply independently verified `information_sha256` and `status_sha256`. Keep the source URLs and acquisition receipts with the inputs.

```sh
bin/civic -store "$layers" import_gbfs -information station_information.json \
  -status station_status.json < pins.json
```

Both publications must precede or equal the target instant and be within 15 minutes of each other. Only installed stations that allow rentals and returns with both stock counts and reports aged 0–900 seconds contribute. Missing stock is `null`. A confirmed zero requires a usable report.

**One-time replay checks on 2026-12-23.** The [information](https://barcelona.publicbikesystem.net/customer/gbfs/v3.0/station_information) and [status](https://barcelona.publicbikesystem.net/customer/gbfs/v3.0/station_status) inputs covered 548 matching stations. The S1 forecast at PC2 for 21:16:27 CET was 27 seconds later than scheduled. Status published at 21:16:06 yielded 154 bikes and 212 free docks across 16 fresh stations within 500 m. One more report was stale. Eight of 75 forecast rows in the selected hour had usable nearby Bicing data. The earlier 33 Cercanías positions all returned unknown Bicing stocks. The [Dispensari rolling CSV](https://opendata.portdebarcelona.cat/dataset/65312eb7-4435-4675-b2ac-854db48c44a1/resource/5ee51163-c18d-4888-9bf8-20a9ffdc4af0/download/01-dispensari_opd_10m_hist.csv) provided six unflagged readings for their hour, averaging 11.7483 °C with 0 mm rain under the [interval-end convention](port-weather.md). These rolling files change. Exact replay requires the original bytes. The [noise catalogue](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=919d1ce6-6d42-4feb-b2db-3a68ff065b7c) only listed monthly measurements through July 2026 at that check.

## Optional server operation

`cmd/civic-collect` is a separate one-shot server command. The CLI and MCP server do not invoke it. No timer is provided or installed. An operator who needs missing history can build that command on a separate Linux host and use a scheduler to invoke `civic-collect -online -root ABSOLUTE_DIR`. Keep the root private and allow one writer. The process takes a nonblocking lock, checks for at least 10 GiB free space and uses a 105-second context deadline. It partitions stores by Madrid ISO week and refreshes timetables daily with a 30-minute retry interval on failures. A still-valid prior edition can cover a refresh failure.

Read `status.json` and the per-sweep reports in `polls/YYYY-Www/`. Investigate partial results and nonzero exits. Point `-store` at one weekly partition. Plan retention externally and monitor disk usage. No automatic pruning or cross-partition aggregation is performed. Collector checks use simulated publisher callbacks. Unattended server operation has not been tested.
