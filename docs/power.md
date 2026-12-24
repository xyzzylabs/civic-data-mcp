# Hourly weather for Catalonia

Select `NASA POWER` or `MERRA-2` explicitly for gridded temperature and corrected precipitation. The default weather plan continues to use XEMA. A missing station or a missing measurement stays missing. The planner never fills it from a model.

The 15 built-in packs support direct requests for April 2025. The [regional example](#check-the-whole-region) also reports coverage at every seat in the Catalan municipal register. A shared cell has one time series even when many municipalities use it.

## Check a city

Build the [CLI and server](../README.md#run-a-two-hour-example) and set `store` to a private snapshot directory. Only `prepare_dataset` needs network access on a cache miss. Check `matches_pin` before accepting a new capture. A changed upstream response needs a separate review.

```sh
echo '{"source_key":"reus-power-2025-04"}' |
  bin/civic -store "$store" -online prepare_dataset
echo '{"city":"reus","query":"MERRA-2","language":"en"}' |
  bin/civic -store "$store" search_datasets
echo '{"city":"reus","datasets":["NASA POWER"],"month":"2025-04"}' |
  bin/civic -store "$store" plan_query |
  jq -e 'select(.status=="ready" and .tool=="get_weather_coverage") | .weather_arguments' |
  bin/civic -store "$store" get_weather_coverage |
  jq '{hours,reanalysis,stations,evidence_id}'
```

Pass `{"evidence_id":"…"}` to `get_evidence` for a verified replay. The same tools and arguments work over MCP stdio. The label `power:reus` in `stations` identifies a grid series. `reanalysis.query_point` gives the coordinates requested from NASA. The query point has no role in a proximity calculation.

Each built-in pack has a `<city>-power-2025-04` key. To populate an empty store for the 15-city check, run this loop once. Reuse an existing store when possible.

```sh
echo '{}' | bin/civic -store "$store" list_cities |
  jq -c '.cities[] | {source_key:(.city+"-power-2025-04")}' |
  while read -r request; do
    echo "$request" | bin/civic -store "$store" -online prepare_dataset |
      jq -e 'select(.matches_pin)' || exit 1
  done
```

The offline overview reports unavailable plans separately. A failure to verify a selected snapshot stops the report.

```sh
sh examples/power-coverage.sh "$store" 2025-04 | jq 'del(.results)'
```

## April 2025 results

Every built-in point had 720 of 720 hours with both variables, or 10,800 complete city-hours across the 15 packs. Grouping by the digest of the hourly values gave seven distinct series. The counts below are per series. Any positive amount, including 0.01 mm, counts as positive. This threshold cannot establish how long it rained at a street or a bike station.

| Municipalities with identical hourly values | Positive hours | Zero hours | Total mm |
|---|---:|---:|---:|
| Barcelona, L'Hospitalet de Llobregat, Sabadell, Sant Cugat del Vallès, Terrassa | 305 | 415 | 36.53 |
| Badalona, Granollers, Mataró | 305 | 415 | 53.25 |
| Girona | 237 | 483 | 29.03 |
| Lleida | 289 | 431 | 41.99 |
| Olot, Vic | 218 | 502 | 40.08 |
| Reus, Tarragona | 278 | 442 | 19.35 |
| Vilanova i la Geltrú | 293 | 427 | 20.80 |

[Time joins](planner.md#supported-requests) keep each input separate. For the 15 available XEMA station codes in 12 municipalities, POWER and XEMA both had temperature and precipitation in 48 of 720 hours per station. Sabadell XF contributed two additional precipitation-only hours. All 13 municipal air captures outside Barcelona shared 30 calendar days with POWER. The air data supports dates here, without an assumed clock for its hourly columns.

For a spatial `join_sources` request, include an independent layer with geometry and set `include_context:true`. POWER stays time-only. In Barcelona, `query_spatial` and `compare_periods` can use the Barcelona POWER snapshot with `weather_station:"power:barcelona"`. A city point cannot represent variations inside the search radius.

## Check the whole region

This is an offline coverage calculation at municipal seats. It does not install 947 city packs or estimate a municipal area average. We matched the five-digit INE codes to the [ICGC seat register](https://analisi.transparenciacatalunya.cat/d/wpyq-we8x). Use the [ordered export](https://analisi.transparenciacatalunya.cat/resource/wpyq-we8x.json?$order=codi_municipi&$limit=2000) with SHA-256 `c816fce892c943ae7e13902818a5c9921e28225e811f3748637e345bf703ac7c` to reproduce the reviewed geography. Both were accessed on 2026-12-23.

The [MERRA-2 grid specification](https://gmao.gsfc.nasa.gov/media/publications/zbly36ziNFDQeVqPhUoFbmYmvh/MERRA-2_GIO_File_Specification-Office_Note_v1.0__2Xts4xu.pdf#page=16) defines nodes every 0.5° of latitude and 0.625° of longitude starting at 90° S, 180° W. We assign a seat to the nearest node on each axis using the original coordinates. Rounding the query coordinates to five decimals changed no assignment. The built-in points covered seven cells containing 510 seats. For each of the 15 remaining cells we requested one additional seat near the node. The [NASA API tutorial](https://power.larc.nasa.gov/docs/tutorials/service-data-request/api/) explains why nearby points can repeat values. Both references were accessed on 2026-12-23.

The April check found **22 complete cells**. There were 15,840 distinct series-hours across 947 seats and 681,840 complete municipality-hours after mapping. Of those seats, 30 had direct exports and 917 used a shared cell. The 917 assignments depend on the grid rule. Data availability says nothing about accuracy in mountain valleys or coastal microclimates.

To recreate this check, use a dedicated store with the 15 built-in captures and save the register as `"$work/seats.json"`. The [extra operator packs](../examples/power-region/extra-packs.json) contain the remaining 15 reviewed API requests. Each is scoped to one municipality. Load them sequentially.

```sh
jq -c '.[]' examples/power-region/extra-packs.json |
  while read -r pack; do
    printf '%s\n' "$pack" > "$work/point.json"
    jq -c '{source_key:.sources[0].key}' "$work/point.json" |
      bin/civic -store "$store" -pack "$work/point.json" -online prepare_dataset |
      jq -e 'select(.matches_pin)' || exit 1
  done

go run ./examples/power-region -store "$store" -seats "$work/seats.json" \
  -month 2025-04 > "$work/municipalities.csv"
```

The CSV keeps the seat, node, actual request, counts, series digest, snapshot and receipt together. Preserve leading zeros in `ine` and `query_ine`. A `direct` row uses its own capture. A `shared_grid` row references the first available INE code in that cell. Use the actual query's `evidence_id` with `get_evidence` in the same store. Uncovered cells produce `unavailable` with blank counts. Conflicting series in one cell, duplicate revisions at a point or an ambiguous coordinate stop the report. Choose a single reviewed revision before running again.

## Source and clock

Credit the [NASA POWER Project](https://power.larc.nasa.gov/docs/acknowledgements/) and NASA GMAO [MERRA-2](https://power.larc.nasa.gov/docs/methodology/data/sources_meteorology/). The [hourly API](https://power.larc.nasa.gov/docs/services/api/temporal/hourly/) returns `T2M` in °C at 2 m and `PRECTOTCORR` in mm/hour. References accessed on 2026-12-23. See the [Reus pack](../internal/packs/catalonia/reus.json) for the exact URL, query point, capture date and input digest.

- Request whole UTC dates, explicitly setting `time-standard=UTC`. Interpret `HR` as the interval start. Of 744 rows from March 31 through April 30, retain the 720 starting from 2025-03-31 22:00 UTC inclusive to 2025-04-30 22:00 UTC exclusive. Those are the April boundaries in Europe/Madrid. The adapter uses elapsed hours across daylight saving changes.
- Each numeric hourly estimate counts as `usable_unflagged`. Both variables are required for a complete hour. A missing row, a blank or `-999` value, and a numeric zero have different meanings. There is no interpolation. The hourly precipitation rate integrated over one hour gives the amount in mm.
- `series_sha256` covers the selected UTC labels and both values in integer hundredths. Each line contains an RFC 3339 UTC timestamp ending in Z, temperature and precipitation separated by commas, then LF. Missing values use empty fields. The source digest and evidence ID separately bind the original capture.
- Operator packs use `pack:<city>:power`, `<city>-power-YYYY-MM.csv` and a `power_point` with `lat` and `lon` at up to five decimals. The adapter checks the canonical URL, UTC month padding, coordinate header, units, row order and precision. Each new month needs a reviewed capture and pin.
