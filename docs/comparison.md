# Compare two periods

`compare_periods` runs over a single month and circle. Each period is an
inclusive start and exclusive end in Europe/Madrid. The CLI and MCP stdio
server accept the same JSON object. The first period is the reference
population for matching. All differences are **first minus second**.

## Compare wet and dry hours

Use the [spatial setup](spatial.md) for the store and the IDs of the
equipment, status and information snapshots. Use the [Dispensari
capture](port-weather.md) for `CIVIC_PORT_ID`. Reimport the pinned
[noise ZIP](barcelona.md) with `-energy`. This adds a separate snapshot
with both minute extrema and hourly equivalent sound levels.

```sh
work=$(mktemp -d)
bin/civic -store "$store" import -manifest "$CIVIC_MANIFEST" \
  -archive "$CIVIC_ARCHIVE" -month 2025-04 -energy > "$work/energy.json"
CIVIC_ENERGY_ID=$(jq -er .snapshot_id "$work/energy.json")
export CIVIC_ENERGY_ID
jq -n '
  {start:"2025-04-01T00:00:00+02:00", end:"2025-05-01T00:00:00+02:00"} as $month |
  {
    noise_snapshot_id:env.CIVIC_ENERGY_ID, equipment_snapshot_id:env.CIVIC_EQUIPMENT_ID,
    noise_monitor_id:"9186",
    status_snapshot_id:env.CIVIC_STATUS_ID, info_snapshot_id:env.CIVIC_INFO_ID,
    weather_snapshot_id:env.CIVIC_PORT_ID, weather_station:"dispensari",
    lat:41.387, lon:2.17, radius_m:500, crs:"EPSG:4326",
    timezone:"Europe/Madrid", grain:"hour",
    first:($month + {precipitation:"wet"}), second:($month + {precipitation:"dry"})
  }' > "$work/comparison.json"
bin/civic -store "$store" compare_periods < "$work/comparison.json" > "$work/answer.json"
jq '{first,second,difference,same_weekday_hour}' "$work/answer.json"
jq '{evidence_id}' "$work/answer.json" | bin/civic -store "$store" get_evidence
```

The fixed April check uses all five snapshots with a real MCP client and
a fresh server for receipt lookup.

```sh
CIVIC_STORE="$store" CIVIC_BIN="$PWD/bin" go test -count=1 -v ./integration \
  -run '^TestCompareReferenceStdio$'
```

## Compare two time windows

Weather is optional for disjoint intervals. This example compares April
16–30 with April 1–15 regardless of precipitation.

```sh
jq 'del(.weather_snapshot_id,.weather_station,.first.precipitation,.second.precipitation)
    | .first.start = "2025-04-16T00:00:00+02:00"
    | .second.end = .first.start' "$work/comparison.json" \
  | bin/civic -store "$store" compare_periods
```

Supply either network or both. Omit the status and information pair for
noise alone. Omit the noise, equipment and monitor fields for Bicing alone.
Both windows share the [spatial rules](spatial.md), source snapshots and
location policy. The operation reads the full interval once without paging.

## What the numbers mean

- Each period accepts `precipitation` set to `any` (default), `wet`
  (positive mm) or `dry` (observed zero). Overlap requires opposite wet and
  dry filters. Both require hourly precipitation from the port, XEMA or
  [NASA POWER](power.md). With the Barcelona POWER snapshot, choose
  `weather_station:"power:barcelona"`. Positive model estimates include
  traces as small as 0.01 mm. All weather is independent of the radius. Unknown rain is
  excluded from both filters and counted separately. Missing temperature
  does not exclude valid precipitation. Daily weather is unsupported.
- `selected_hours` and `selected_dates` describe the period after filtering.
  Each metric has its own usable hours. Empty groups and unmatched
  comparisons have null values. Zero is observed. Repeated local clock
  hours with different offsets remain distinct elapsed hours.
- Bicing uses the last fresh in-radius update per station in the hour.
  The station must be in service and the report lag must be 0–900 seconds.
  No fresh station or a missing bike total removes the hour from all bike
  measures. Each usable hour contributes equally to mean total bikes,
  mean bikes per fresh station and mean fraction of those stations with
  zero bikes. Multiply a share difference by 100 for percentage points.
  Inventories are asynchronous. They cannot establish trip counts.
- Noise uses one named installation in the circle at the observation date.
  `-energy` requires one finite numeric value in every UTC minute slot.
  An extra, missing or invalid keyed row disqualifies that monitor-hour.
  Second offsets within each minute are allowed. For equal durations,
  `LAeq = 10 log10(mean(10^(L/10)))`. Apply this to minutes, then to
  complete hours. The median of hourly LAeq describes a typical hour.
  Units are inferred from `Nivell_LAeq_1min` and calibration is unverified.
  See the [FHWA Noise Measurement Handbook](https://www.fhwa.dot.gov/ENVIRonment/noise/measurement/fhwahep18065.pdf#page=159)
  for energy averaging, accessed 2026-12-18.
- `same_weekday_hour` pairs each valid first hour with every valid second
  hour at the same local weekday and clock hour. Average within each set of
  matches and then across matched first hours, using linear energy for
  sound. Hours without a match drop out. A second hour can be reused.
  The response counts distinct hours on each side and pairs separately.
  The two `common_station_` measures use only station IDs present in both
  hours of each pair. A pair with no common ID is excluded. `station_pairs`
  counts the summed intersections. Reversing the groups can change the
  weights and the size of the matched difference.

## April 2025 check

In the example circle, Dispensari recorded precipitation in 16 of 720
hours across six dates. All 16 matched 53 distinct dry hours. Bicing had
usable inventories for all 720 hours. Monitor 9186 had complete data for
16 wet and 701 dry hours. Three dry midnight hours had a missing minute
(April 14 and 18) or an extra reading in one minute (April 17).

| Measure | Wet | Dry | Difference | Difference at matching times |
|---|---:|---:|---:|---:|
| Bikes per fresh station | 10.07 | 8.10 | +1.97 | +0.50 |
| Mean share of empty stations | 2.37% | 8.97% | −6.60 pp | −1.94 pp |
| Equivalent sound level | 63.86 dB | 62.43 dB | +1.43 dB | +0.23 dB |

Restricting each matched pair to the same stations gives 10.06 vs 9.59
bikes per station and 2.41% vs 4.33% empty stations. This uses 814
station comparisons in 53 hour pairs. Ten of the wet hours occurred on
April 2 and 26. Excluding only the wet hours on April 26 changes the
matched sound difference to −0.82 dB. The result is sensitive to individual
events. The port station lies outside this circle and has no per-reading
quality flags. These observations describe a single area and month.
They cannot isolate an effect of rain.

Sources accessed 2026-12-18 include the Ajuntament de Barcelona
[noise](barcelona.md), [equipment](spatial.md) and [Bicing](bicing.md) files.
The [Dispensari observations](port-weather.md) and derived precipitation
are attributed to Autoritat Portuària de Barcelona under
[CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
