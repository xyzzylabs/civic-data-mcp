# Bicing state and station positions

Two monthly files answer different questions. `ESTACIONS` records bike and
dock inventories. `INFORMACIO` records where the stations were observed.
Keep their timestamps separate. Neither feed is a trip log.

## Import two pinned files

Build the [CLI and server](../README.md) and install `bsdtar` with 7z support
on the import machine. Set `CIVIC_STATUS` and `CIVIC_INFO` to the two original
archive paths. Set `CIVIC_MANIFEST` to the trusted pin file. The example below
uses the Ajuntament de Barcelona distributions captured on 2026-12-18.
The URLs are identifiers. The application never fetches them. Redirect
destinations and distribution rights are unverified. Keep archives outside Git.

```json
{
  "access_date": "2026-12-18",
  "inputs": [
    {
      "file": "2025_04_Abril_BicingNou_ESTACIONS.7z",
      "url": "https://opendata-ajuntament.barcelona.cat/data/dataset/6aa3416d-ce1a-494d-861b-7bd07f069600/resource/885bbac5-a0d8-425e-919a-a4a855808785/download",
      "catalogue": "https://datos.gob.es/es/catalogo/l01080193-estado-de-las-estaciones-del-nuevo-bicing-de-la-ciudad-de-barcelona1",
      "sha256": "a4f854e4236725123375139dd673121f349a7c9e674681cf34d0e1bc8343623e"
    },
    {
      "file": "2025_04_Abril_BicingNou_INFORMACIO.7z",
      "url": "https://opendata-ajuntament.barcelona.cat/data/dataset/bd2462df-6e1e-4e37-8205-a4b8e7313b84/resource/7fd52223-09fa-434b-bae2-4bf44a3d059d/download",
      "catalogue": "https://datos.gob.es/es/catalogo/l01080193-informacion-de-las-estaciones-del-nuevo-bicing-de-la-ciudad-de-barcelona1",
      "sha256": "5040adf8de72c26ebeffd2cb25b77731af7d429c4edf8c1b3d7d6aad8daaae5c"
    }
  ]
}
```

```sh
work=$(mktemp -d)
store="$work/store"
bin/civic -store "$store" import -manifest "$CIVIC_MANIFEST" \
  -archive "$CIVIC_STATUS" -month 2025-04 > "$work/status.json"
bin/civic -store "$store" import -manifest "$CIVIC_MANIFEST" \
  -archive "$CIVIC_INFO" -month 2025-04 > "$work/info.json"
status_id=$(jq -er .snapshot_id "$work/status.json")
info_id=$(jq -er .snapshot_id "$work/info.json")
```

Use [multilingual search](search.md) to find existing snapshots. For example,
`bicing` returns both datasets. A month filter selects local editions before
pagination. Use explicit snapshot IDs when multiple editions are available.

To match status updates to the latest usable position and to nearby
noise reports, see [spatial queries](spatial.md).

## Count hours

```sh
jq -n --arg id "$status_id" '{snapshot_id:$id, timezone:"Europe/Madrid", grain:"hour",
  start:"2025-04-01T00:00:00+02:00", end:"2025-05-01T00:00:00+02:00"}' |
  bin/civic -store "$store" get_coverage > "$work/coverage.json"
jq '{rows, reporting_ids, occupied_id_hours, possible_id_hours, fresh, quality,
     import_excluded}' "$work/coverage.json"
```

`rows` counts in-window updates keyed by station ID and `last_updated`.
`fresh` requires `IN_SERVICE` and a lag from `last_reported` to `last_updated`
of 0 through 900 seconds inclusive. Both counts use the same ceiling of all
reporting stations in the window times elapsed hours. Each station contributes
at most once per hour to each occupancy measure.

`import_excluded` counts unkeyed and outside-month rows for the source.
`excluded.outside_window` counts keyed rows in that month outside the
request. `clock.total` covers the complete file. Noise-specific clock counters
are unused for Bicing. All Bicing timestamps are Unix seconds.
The first four quality counts partition non-fresh rows in precedence order.
Missing inventories, zero bikes and bike type mismatches are independent
diagnostics. Totals are preserved when the type breakdown disagrees.

## Historical editions

The April 2024 [status archive](https://opendata-ajuntament.barcelona.cat/data/dataset/6aa3416d-ce1a-494d-861b-7bd07f069600/resource/03816585-7818-41ca-bc18-fdf56f839fb6/download)
and [information archive](https://opendata-ajuntament.barcelona.cat/data/dataset/bd2462df-6e1e-4e37-8205-a4b8e7313b84/resource/b2beec06-8954-44bc-8177-cfaa5b8fc25c/download)
were captured on 2026-12-18. Use their own pins and `-month 2024-04` for
both imports. The reader selects the layout from the exact header. The
20-column information file stores `last_updated` in column 15, and the
19-column file in column 17. Both publish coordinates in columns 4 and 5.

The extended parser `bcn-bicing-7z/v2` handles the 20-column layout and
preserves two additional states, `NOT_IN_SERVICE` and `PLANNED`. Both
contribute to `quality.not_in_service` and neither counts as fresh.
These changes preserve the v1 layouts of the stored series. Imports without
the additional features retain the earlier parser identity.

In the 2024 status file, 3,498 in-month rows reported a negative electric
bike count. The parser accepts this pattern only when the mechanical count
is present and nonnegative and both components sum to the published total.
`quality.negative_bike_type` counts these rows. The 1,688 negative totals
appear in both `quality.negative_bikes` and `quality.missing_bikes`. They
produce null bike inventories. Other published totals remain available.
Freshness still measures timing and service, independent of inventory.

| April capture | Keyed status updates | Reporting stations | Fresh updates | Stations with positions |
|---|---:|---:|---:|---:|
| 2024 | 4,388,379 | 511 | 4,373,988 | 512 |
| 2025 | 4,421,203 | 515 | 4,376,742 | 517 |

## Look up a station

```sh
jq -n --arg info "$info_id" --arg status "$status_id" \
  '{snapshot_id:$info, status_snapshot_id:$status, station_id:"58"}' > "$work/station.json"
bin/civic -store "$store" get_station_history < "$work/station.json" > "$work/history.json"
jq '{matched_ids, moved_station_ids, stable_ids, runs}' "$work/history.json"
jq '.+{at:"2025-04-09T17:46:00+02:00"}' "$work/station.json" |
  bin/civic -store "$store" get_station_history > "$work/instant.json"
jq '{position, state, warnings}' "$work/instant.json"
jq '{evidence_id}' "$work/instant.json" | bin/civic -store "$store" get_evidence
```

- `snapshot_id` selects the information snapshot. `status_snapshot_id`
  optionally adds the status snapshot for the same month and source type.
  The receipt binds both IDs. `get_evidence` returns `history` with `source`
  and, when joined, `status_source`.
- Omit `station_id` to page through observed positions in station ID string
  order, then by time. `limit` is 1–20 runs, default 10. Pass `next_cursor`
  as `cursor` with the same arguments. A run groups consecutive metadata
  updates at identical coordinates. A missed update, unusable coordinate,
  displacement or gap over 900 seconds starts a new run. Its first and last
  observations are inclusive. No exact physical move time is inferred.
- For an instant, supply `station_id` and `at` with a second-resolution
  RFC3339 timestamp. This returns `position` and optional `state` instead
  of paginated runs. The position must exist at the latest metadata tick
  at or before the instant. Inventory uses the station's latest prior or
  simultaneous update. Each lookup expires after 900 seconds, an explicit
  local policy. Null means missing or expired. `fresh_at_update` separately
  checks publisher report lag. The application does not carry data from
  another month or substitute a future position.
- Monthly summaries are independent of pagination, station and instant filters.
  They describe the full edition and can include changes after `at`.
  Plausible coordinates require 41 < latitude < 42 and 2 < longitude < 3.
  Movement is strictly over 25 m from the first plausible in-month position
  using a local equirectangular approximation with a 6,371,000 m Earth radius.
  With status, movement is evaluated among matched station IDs. Stable totals
  exclude unmatched and moved IDs. They measure status presence for that set,
  without guaranteeing contemporaneous coordinates for each hour.

## Checks and limits

The operator verifies the SHA-256 pin before starting `bsdtar` on the private
staged file. Only a single matching regular CSV member is accepted, streamed
through stdout with a 1 GiB and three-minute limit. No file is extracted
to disk. Replay verifies the stored archive and derived index using Go alone.

Bicing requires a supported UTF-8 header and one CSV record per physical
line, with a 16 KiB buffer. Caps are 8 million rows, 2,048 stations,
50,000 rows per station, 100,000 distinct metadata times and 250,000 runs.
Unknown service codes and conflicting values at one station update fail
import. Repeat checks compare the stored fields, including the mismatch
flag rather than each component of the bike breakdown. Station histories
are stored as per-station zlib streams of fixed-width little-endian records.
The snapshot hash covers the actual serialized index.

Run `go test -count=1 -v ./integration -run 'TestBicingStdio|TestCatalogStdio'`
for synthetic archives and real stdio calls. To compare with an independent
April reference, set `CIVIC_BICING_REFERENCE` to its local JSON file and run
the following with the variables defined above.

```sh
CIVIC_BIN="$PWD/bin" CIVIC_BICING_STORE="$store" CIVIC_STATUS_ID="$status_id" \
  CIVIC_INFO_ID="$info_id" go test -count=1 -v ./integration -run '^TestBicingReference$'
```

The opt-in test expects `bicing_snapshots`, `bicing_service_lag_0_900s`,
`bicing_outside_month`, `bicing_unkeyed_rows` and the filename-based matched
and moved station counts. It passes only tool arguments to the products.
