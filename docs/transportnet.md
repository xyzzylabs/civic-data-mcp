# Scheduled transit and destination access

Use one verified [GTFS Schedule edition](gtfs-rail.md) for all legs of a journey. The three tools work offline over the CLI and MCP. In a [modular deployment](modules.md#add-a-provider), enable `transportnet` for routing. The `spain` provider separately offers `list_gtfs_schedules` and `read_gtfs_schedule` for selecting an edition and looking up exact stop IDs.

| Tool | Question | Scope |
| --- | --- | --- |
| `route_transit` | When can I first arrive at another station? | One earliest scheduled journey with boarding and alighting stops |
| `transit_isochrone` | Which stations could I reach by a deadline? | All qualifying stations, paginated with WGS84 GeoJSON |
| `analyze_accessibility` | Which public destinations fall within the travel budget? | A weighted destination set, including a final walk |

## Select a departure

Run `echo '{}' | bin/civic -store "$store" list_gtfs_schedules` against your existing store. Choose `schedule_id` from the saved editions, an exact `origin_stop_id` from that feed and a `departure` instant with seconds and a UTC offset or Z. Keep identifiers as strings. A platform selects its whole parent station. The traveler starts ready to board. The first wait counts against the budget.

Set `budget_minutes` from 1 to 360. Arrivals exactly at the deadline qualify. The default `max_transfers` is two, with values from zero for direct trips through four. The default `transfer_minutes` is five, adjustable from 1 to 60. These are modeling assumptions. Check local change times before relying on an itinerary.

The following Bash commands use the [FGC schedule](https://www.fgc.cat/google/google_transit.zip) retrieved on 2026-12-23. They require that exact edition in the selected store. For another edition, select a date and stop IDs that it covers.

```bash
id=25bcfb7ce0a61d2498fb1496c2631f6a4bd512a11917b41ab31adbdeaa0042ca
request=$(jq -n --arg id "$id" '{
  schedule_id:$id, departure:"2026-12-23T08:00:00+01:00",
  origin_stop_id:"PC", budget_minutes:60
}')
jq '. + {destination_stop_id:"TR"}' <<<"$request" |
  bin/civic -store "$store" route_transit |
  jq '{status,arrival,elapsed_seconds,rows}'
```

The saved edition schedules S1 from Barcelona Plaça Catalunya platform PC2 at 08:00 to Terrassa Rambla platform TR1 at 08:45:30. This is a scheduled journey. It provides no evidence of an actual arrival.

## Read the isochrone

```bash
jq '. + {budget_minutes:45,geometry:"walk_catchments",limit:20}' <<<"$request" |
  bin/civic -store "$store" transit_isochrone |
  jq '{reachable_stations,reachable_stations_without_coordinates,next_offset,rows}'
```

The saved run reached 28 stations including the origin. Pass `next_offset` as `offset` in the same request to see more. Each page contains up to 20 stations ordered by arrival and then ID. Counts describe the full search. The `geojson` feature collection omits stations without coordinates. By default `geometry:"stations"` shows station points.

For `walk_catchments`, each reachable station has an idealized walking envelope under the remaining time. Its radius is the smaller of the remaining walking range and `max_walk_m`. The shape is a 48-sided approximation on a sphere with radius 6,371 km. A zero-radius shape stays a point. Polygons overlap, so adding their areas would double count space. Barriers, crossings, station exits and footpaths can materially change actual access.

## Count reachable opportunities

Supply `targets` with 1 to 20 distinct public destination IDs, WGS84 `lat` and `lon` in decimal degrees, and optional integer `weight` from 1 to 1,000,000. The default weight is one. The caller defines the opportunity set and its units. Different IDs at the same coordinates count separately. The whole request must fit in 4 KiB.

Both geographic tools use `walk_m_per_minute` (30–120, default 75) and `max_walk_m` (1–3,000, default 750). The engine tests each destination against every reachable geocoded station, including walking directly from the origin. It uses exact great-circle distance and rounds walking time up to whole seconds. A destination counts once using the fastest modeled option. The `access` summary separates reached and unknown counts and weights. If an otherwise unmatched destination could have been served by a reachable station with missing coordinates, its status is `unknown`. Coverage gaps in the schedule itself can still hide journeys.

## Interpretation and limits

- The engine scans active trips in boarding rounds. Each round reads previous-round arrivals. Service calendars include weekday rules and dated additions and removals. Each GTFS service day starts at local noon minus twelve elapsed hours, including on daylight-saving transition days. Trips can continue beyond midnight. A departure past the final calendar date requires a continuing scheduled pickup inside the search window.
- Only regular timed boarding and alighting count. Approximate timepoints, pickup windows, booking requirements, missing event times and restricted pickup or drop-off can prevent a match. A passenger may stay aboard through such stops. There is no interpolation.
- Transfers use the strictest applicable published minimum or prohibition at the station pair, including conditional rules applied conservatively across the station. A different station requires an explicit unconditional timed connection. In-seat transfers and frequency-based schedules are unsupported. Different feeds are never spliced. Check the [schedule reader](gtfs-rail.md#interpret-matches) for import limits.
- A zero-length trip to the origin is a match. `no_route_in_budget` and `no_match_in_budget` mean the query found no qualifying journey under this model. No conclusion follows about availability outside the feed, actual cancellations, fares, step-free access or walking safety.
- Every call verifies the saved edition and archive. The response includes its provenance, the normalized request and a SHA-256 digest of the compact Go response before adding `result_sha256`. Bounds include 500,000 restricted stop times, 100,000 transfer records, 500,000 candidate trip instances, eight million candidate stop times and 512 KiB per response. Publisher-supplied names are untrusted text.
