# Barcelona radius queries

`query_spatial` takes one or both networks, a circle and a window within
one Barcelona month. The CLI and MCP stdio server run the same code.
Each result includes its normalized request, rules, warnings and an evidence ID.
Use the [reviewed source pack](packs.md) for automatic preparation. The operator can also import local files.

## Prepare a month

Start with the [noise ZIP](barcelona.md) and [two Bicing archives](bicing.md).
Set `CIVIC_ARCHIVE`, `CIVIC_STATUS`, `CIVIC_INFO`, `CIVIC_EQUIPMENT` and
`CIVIC_DAILY` to the original paths. Use a single `CIVIC_MANIFEST` containing
the pins for all five inputs if they share an access date. Otherwise use the
corresponding manifest for each import. These two extra pins describe the
municipal capture of 2026-12-18. Keep the files outside the repository.

```json
{
  "access_date": "2026-12-18",
  "inputs": [
    {
      "file": "XarxaSoroll_EquipsMonitor_Soroll.csv",
      "url": "https://opendata-ajuntament.barcelona.cat/data/dataset/cbecfbef-c925-4838-94ff-0c88e7a7b5f5/resource/f4562942-1fd8-48fb-9e9d-d41088f97a03/download",
      "catalogue": "https://datos.gob.es/es/catalogo/l01080193-instalaciones-de-la-red-de-monitorizacion-del-ruido-ambiental-de-la-ciudad-de-barcelona",
      "sha256": "b0bc66d75c8f628b433886cf28e925d872e0d6a3951a1399519561c451c0d8ed"
    },
    {
      "file": "2025_MeteoCat_Detall_Estacions.csv",
      "url": "https://opendata-ajuntament.barcelona.cat/data/dataset/cf1de5ca-9d1c-424c-9543-8ab23e7f478e/resource/00904de2-8660-4c41-92e3-66e7c87265be/download",
      "catalogue": "https://datos.gob.es/es/catalogo/l01080193-medidas-de-las-estaciones-meteorologicas-de-la-ciudad-de-barcelona1",
      "sha256": "742baf3877c8f378ebfd08f9be7c019ae88ef8b76aac017ed995f80b684be711"
    }
  ]
}
```

```sh
work=$(mktemp -d)
store="$work/store"
import_april() {
  bin/civic -store "$store" import -manifest "$CIVIC_MANIFEST" -month 2025-04 \
    -archive "$@" | jq -er .snapshot_id
}
export CIVIC_STORE="$store"
CIVIC_LEVEL_ID=$(import_april "$CIVIC_ARCHIVE" -levels)
CIVIC_EQUIPMENT_ID=$(import_april "$CIVIC_EQUIPMENT")
CIVIC_STATUS_ID=$(import_april "$CIVIC_STATUS")
CIVIC_INFO_ID=$(import_april "$CIVIC_INFO")
CIVIC_DAILY_ID=$(import_april "$CIVIC_DAILY")
export CIVIC_LEVEL_ID CIVIC_EQUIPMENT_ID CIVIC_STATUS_ID CIVIC_INFO_ID CIVIC_DAILY_ID
```

With an existing store, use [search](search.md) and select the snapshot
IDs directly. `-levels` creates an additional index for the same ZIP.
An earlier `hour-presence/v1` index can answer presence questions with
`levels: null`. No stored snapshot is changed by a new import.

## Query and verify

```sh
jq -n '{
  noise_snapshot_id:env.CIVIC_LEVEL_ID, equipment_snapshot_id:env.CIVIC_EQUIPMENT_ID,
  status_snapshot_id:env.CIVIC_STATUS_ID, info_snapshot_id:env.CIVIC_INFO_ID,
  weather_snapshot_id:env.CIVIC_DAILY_ID, weather_station:"X4",
  lat:41.387, lon:2.17, radius_m:500, crs:"EPSG:4326",
  start:"2025-04-01T12:00:00+02:00", end:"2025-04-01T13:00:00+02:00",
  timezone:"Europe/Madrid", grain:"hour"
}' > "$work/area.json"
bin/civic -store "$store" query_spatial < "$work/area.json" > "$work/result.json"
jq '{rows,daily_context}' "$work/result.json"
jq '{evidence_id}' "$work/result.json" | bin/civic -store "$store" get_evidence
CIVIC_BIN="$PWD/bin" go test -count=1 -v ./integration -run '^TestSpatialReferenceStdio$'
```

For the pinned example, an independent CSV pass found two registered
monitors within 500 m. One reported 60 numeric minute values from 51.8 to
76.4. Fifteen stations reported 180 fresh updates. Their last fresh reports
sum to 209 bikes. The municipal X4 row for that date contains TM 14.6
and PPT 0. The optional reference test compares both clients with these
counts. `go test -count=1 -v ./integration -run '^TestSpatialStdio$'`
exercises all five inputs including synthetic XEMA without publisher data.

Omit both fields of an unwanted network or weather pair. At least one
network is required. Use `limit` from 1 to 20 hours, default 10. Until
`next_cursor` is empty, send it as `cursor` with otherwise identical
arguments. Each page has its own receipt. `window_hours` covers the whole
request. The answer retains empty hours and distinguishes an unrequested
layer (null), zero reports and an observed zero. The clock uses elapsed
hours with the original local offset in `[start,end)`. Supply a separate
query per month. The cursor and receipt encode information about the
request and must stay private.

## What the join measures

- The pilot accepts WGS84 centres at latitude 41.30–41.48 and longitude
  2.05–2.25. This rectangle bounds the query centre only. The radius is
  inclusive from 1 to 10,000 m. For angles in radians use
  `6371000 × hypot(Δlon × cos(mean latitude), Δlat)`. This local approximation
  can differ from a geodesic near the cutoff.
- The circle is the main aggregation area. `both_reporting` requires at
  least one report per network anywhere inside it in the same elapsed hour.
  `shared_cells` counts 250 m squares containing reports from both networks.
  `fresh_shared_cells` also requires a fresh Bicing update in each counted
  square. Project east and north from 41° N, 2° E with the same radius,
  scaling longitude by cos(41.4°). Divide each coordinate by 250 and floor.
  These summaries cannot establish simultaneous readings or causation.
- Match noise by `Id_Instal` and date in the equipment register through the
  capture date. Installation and removal days count, with uncertain
  timing flagged by `date_boundary_ids`. Overlapping intervals fail import.
  Registered counts describe plausible positions in the register. A
  reporting ID requires at least one numeric minute. `levels` counts rows
  including repeats and reports extrema across the selected observations.
  The dB unit is inferred from LAeq and calibration is unverified.
  With [`-energy`](comparison.md), `complete_ids` counts reporting monitors
  with a complete hour. Only the nearest reporting monitor can supply
  `nearest_hourly_laeq_db`. If incomplete, that field is absent. Use
  `compare_periods` to hold the monitor ID fixed across both windows.
- The default `location_policy` is `observed`. For every in-month
  `last_updated`, use the most recent information tick at or before that
  instant within 900 seconds. Skip an absent station even if its location
  is known at another tick. No position from the previous month is carried
  over. The retrospective `stable` policy uses the first plausible monthly
  point and drops stations ever observed over 25 m from it in that month.
  It can use future information and is unsuitable for as-of analysis.
- Count a station once per hour in the circle even if it changes cells.
  `IN_SERVICE` and a report lag of 0–900 seconds at the update qualify as
  fresh. `bikes` sums each station's last fresh in-radius observation,
  including zero. No fresh station or a missing selected inventory gives
  null. A station may have left the circle later. These asynchronously
  sampled stocks cannot count trips. The total eligible station population
  is unknown where information or status ticks are missing.
- Citywide missing-location and moved counts precede the radius filter.
  Add those, outside rows and inside rows to recover keyed Bicing rows.
  For noise, sum unlocated, outside and reporting ID counts. Each nearest
  point uses the nearest reporting position with lexical ID tie-breaking.
  Weather is independent time context and does not pass through the circle.

## Weather inputs

Choose a single weather snapshot and its station. Select `dispensari`
for the [port ten-minute CSV](port-weather.md), or `X4`, `X8` or `D5`
for XEMA and the municipal daily CSV. Use `get_weather_coverage`
for an hourly snapshot before choosing a series. Use `power:barcelona` with the
[Barcelona NASA POWER snapshot](power.md) for gridded hourly context.
Its query point is independent of the radius. Sources remain separate.

The municipal CSV contributes a separate `daily_context` per distinct
date label on a page. Raw TM and PPT have no verified clock, units or
quality flag in this profile. Hourly `weather` stays null. Deduplicate
dates when combining pages.

For hourly observations, `bin/civic xema-source 2025-04` prints a pin
template with the exact public XEMA URL. It never makes a request. The
operator supplies the local JSON response, a trusted digest and the
capture date. The bounded query covers one Barcelona month in UTC. All
six series fit below the 10,000-row cap even in a 745-hour month. The
reader rejects responses over 4 MiB, unexpected fields, wrong time bases,
duplicate keys and rows outside the edition. Keep the original file name.

```sh
# CIVIC_XEMA points to xema-2025-04.json. Supply the trusted digest and date.
bin/civic xema-source 2025-04 |
  jq --arg hash "$XEMA_SHA256" --arg date "$XEMA_CAPTURE_DATE" \
    '{access_date:$date,inputs:[. + {sha256:$hash}]}' > "$work/xema-pin.json"
bin/civic -store "$store" import -month 2025-04 -manifest "$work/xema-pin.json" \
  -archive "$CIVIC_XEMA" > "$work/xema.json"
jq --arg id "$(jq -er .snapshot_id "$work/xema.json")" \
  '.weather_snapshot_id=$id' "$work/area.json" | bin/civic -store "$store" query_spatial
```

The regional reader treats `data_lectura` as the start of a UTC interval.
Only `SH` half-hours with `V` quality qualify. Two distinct slots are
required independently for each variable. Average the two temperature
means in °C and sum the two precipitation totals in mm. A missing slot,
unverified flag, missing value or invalid reading yields a null variable
with coverage counts. Preserve valid zero. No station substitution or
interpolation occurs. The XEMA v2 parser reports missing and rejected
quality flags separately from malformed numbers in the source receipt.

Sources accessed 2026-12-18 include the [Generalitat field dictionary](https://analisi.transparenciacatalunya.cat/api/views/nzvn-apee)
for the clock and flags, the [XEMA variable dictionary](https://analisi.transparenciacatalunya.cat/resource/4fb2-n3yi.json)
for codes 32 and 35 and [Meteocat interval definitions](https://www.meteo.cat/wpweb/divulgacio/equipaments-meteorologics/estacions-meteorologiques-automatiques/xarxa-destacions-meteorologiques-automatiques-xema/informacio-sobre-les-dades-meteorologiques-de-les-ema-que-es-mostren-al-web/)
for the aggregation rules. The two municipal sources are linked in the pins above.

## April XEMA check

The [XEMA dataset](https://analisi.transparenciacatalunya.cat/d/nzvn-apee)
was queried on 2026-12-18 with the exact URL from `civic xema-source 2025-04`.
The response covers [2025-03-31 22:00, 2025-04-30 22:00) UTC.
Its SHA-256 is `dff5f5a3356b0de5c9a5ae7dd58a70a3607c0457e7102034ac99735a8d0a2bd6`.
This digest identifies the captured response. The publisher may update
values or quality flags in a later export.

| Station | Temperature rows | Precipitation rows | Hours with both measures validated |
|---|---:|---:|---:|
| D5 | 1,234 | 1,249 | 48 |
| X4 | 1,440 | 1,440 | 48 |
| X8 | 1,440 | 1,440 | 48 |

The 8,243 unique station-variable-time records agree with a separate
grouped count from the API. Of these, 576 carry V, 7,666 lack a flag and
one carries T. All 397 absent half-hour observations are at D5. Each
station supports the same 48 local hours from April 28 at 02:00 up to
April 30 at 02:00, exclusive. All validated precipitation totals were
zero. No inference about rainfall in the remaining 672 hours is supported.

For the 500 m example, compare X4 at noon on April 1 (both weather
values null) with April 28 (20.8 °C and 0 mm). The temperature is the
mean of 20.7 and 20.9 °C. Both hours retain the underlying noise and
Bicing observations. With the four municipal IDs exported as above,
run the opt-in test against these exact bytes.

```sh
export CIVIC_XEMA_ID=$(jq -er .snapshot_id "$work/xema.json")
CIVIC_BIN="$PWD/bin" go test -count=1 -v ./integration -run '^TestXEMAReferenceStdio$'
```

## Archived XEMA query

The historical `weather.json` profile accepts the alternate [XEMA query](../internal/adapters/weather/source.go)
with the captured column order and a 15,000 row limit. Supply the Barcelona
month on import. The April 2024 export captured on 2026-12-18 contains
8,634 half-hour records across D5, X4 and X8. All lack `codi_estat`.
Each station and variable also lacks one slot. The result is zero validated
hours for all three stations. Use [query_data](sources.md) to inspect raw
readings. A numerical zero without the required flag cannot establish dry weather.
