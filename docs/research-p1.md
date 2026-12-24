# Barcelona Research Edition · P1

The private P1 package adds a quality report, supporting observations, a spatial audit and an [isolated measurement reader](research-window.md) to the [municipal panel](research.md). The reference period is January 2024 through December 2025 in Europe/Madrid. Data checked on 2026-12-23. Original archives, restricted inputs and derived operator files stay outside Git.

## Read the report

Use the checkout root and the installed local packages. The [pinned inputs](../examples/research/quality-2024-2025.json) identify the source dataset and all component results. The quality ID identifies the exact report used for the API, independent of the interface. Preserve this ID and the private inventory digest separately.

```sh
base=.local/research-2024-2025
p=.local/research-p1-2024-2025
quality=46039ce838363bbaf4e95812976de4040c0c7c01d60ac5b242f9a21fea0804e0
jq -n --arg id "$quality" '{quality_sha256:$id,period:"2025-11"}' |
  bin/civic -store "$p/report" get_research_quality |
  jq '{hours,bicing_hours,citybikes_hours,unresolved_bike_hours,xema_strict_hours,
       xema_checked_hours,districts:[.districts[]|{name,both_usable,secondary_with_noise}]}'
```

Start `bin/civic-data-mcp -store "$p/report"` for the ordinary offline MCP interface. Pass the same JSON object to `get_research_quality`. Use `all`, `YYYY` or `YYYY-MM`. The tool verifies the document digest and reconciles every district, period, count and denominator including periods outside the query. A successful response verifies the report. Rechecking source bytes requires the separate replay below. The operator report contains place and time information. Keep it outside blind runs.

- `report/index.html` shows the selected period, underlying denominators and a two-year grid with district highlighting. Its map always covers both years.
- `report/coverage.csv` has ten districts for each of 27 periods. Choose one level of aggregation when summing rows.
- `report/hourly.csv` links one row per elapsed UTC hour to `hour_id`, local offset, primary presence, supplementary events, joint support and weather availability. Use `weather/hourly.csv` for measured values and flags. Join on `hour_id` and verify UTC equality. Calendar months follow local boundaries even when the archive partition uses UTC.
- `districts/hourly.csv` and `secondary/hourly.csv` use `hour_id,district_code`. The secondary table covers primary gaps only. `bicing/stations.csv.gz` is the separate, irregular change-event summary. A missing station or a blank value represents an unknown.

## Findings and use limits

| Quantity | 2024 | 2025 | Total |
|---|---:|---:|---:|
| Elapsed hours | 8,784 | 8,760 | 17,544 |
| Bicing municipal reports anywhere | 8,717 | 7,754 | 16,471 |
| CityBikes changes inside citywide primary gaps | 0 | 1,006 | 1,006 |
| Hours with neither signal | 67 | 0 | 67 |
| All three XEMA stations, validated | 54 | 3,950 | 4,004 |
| All three XEMA stations, validated or daily consistent | 7,848 | 7,167 | 15,015 |
| At least one such station or complete port observation | 8,520 | 8,688 | 17,208 |
| NASA POWER, model only | 8,784 | 8,760 | 17,544 |
| Local cell-hours with usable primary noise and Bicing | 4,730,211 | 4,532,445 | 9,262,656 |
| Also strict three-station weather at that hour | 29,767 | 1,752,446 | 1,782,213 |
| Also three-station weather including daily checks | 4,227,542 | 3,602,785 | 7,830,327 |
| Separate CityBikes changes and noise during gaps | 0 | 592,893 | 592,893 |

- [Municipal and secondary Bicing](research-bicing.md). All 720 missing November hours had secondary changes. Station-minute stock matched on 987,262 of 1,185,596 overlapping records. Capacity, device time and continuous reporting remain unverified. No primary fraction-change value was imputed. Bike-share data by CityBikes contributors and available from [data.citybik.es](https://data.citybik.es/).
- [Districts](research-districts.md). Of 32,895,000 possible cell-hours, 28.16% support both primary features. The two-year district range is 10.04% to 90.19%. Weather joins require temporal concurrence only. The three weather stations represent city context. They are outside the local 500 m rule.
- [Observed weather](research-weather.md). Daily consistency is a retrospective same-source check. It includes provisional or unflagged data. A matching daily total cannot certify the timing of precipitation. The port has its own cadence and no provider validation flag. Keep the 336 unsupported hours explicit under the checked-station-or-port rule.
- [NASA POWER](power.md). The [24 monthly pins](../examples/research/power-2024-2025.json) use the municipal point (41.38272, 2.17703), [POWER hourly UTC](https://power.larc.nasa.gov/docs/services/api/temporal/hourly/) and its [start-of-hour convention](https://power.larc.nasa.gov/docs/faqs/other/), accessed 2026-12-23. Each input spans whole UTC days surrounding a local month. The existing Go adapter checks units, clock, coordinates, missing codes and duplicates. The Python join independently recomputes every retained key and value. T2M is in degrees Celsius, PRECTOTCORR is in mm/hour. The gridded MERRA-2 series belongs in a separate regional comparison. Credit NASA POWER and NASA GMAO.

## Offline replay

The P1 binaries require the project Go toolchain. The ordinary replay uses Python 3.9+ with timezone data, jq, shasum and the previously checked station export. The optional full replay additionally reads the four Parquet files with DuckDB and reopens the 23 municipal 7z archives with bsdtar. Python 3.14 and DuckDB 2.0.1 were used for that check. Point `PYTHON` to an existing interpreter with those dependencies. The scripts do not install packages.

```sh
go build -trimpath -o bin/ ./cmd/civic ./cmd/civic-data-mcp ./cmd/civic-districts \
  ./cmd/civic-isolate ./cmd/civic-reanalysis
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/civic-window ./cmd/civic-window
(cd "$p" && shasum -a 256 -c SHA256SUMS)
work=$(mktemp -d)
scripts/research_p1_replay.sh bin "$base" "$p" "$work/rebuilt"
# Alternatively use a fresh target and the pinned DuckDB environment.
scripts/research_p1_replay.sh bin "$base" "$p" "$work/full" --with-parquet
```

Each path rebuilds district and secondary support, observed weather, regional context, quality summaries and the isolated view with its original run key. The output must match the pinned operator report and view byte for byte. Supply an unused destination. Do not mix inputs from different releases. A new measurement window needs a separate key.

For an independent rebuild of the primary export use the [P0 instructions](research.md). The P1 reference build used application version 0.24.0. The unchanged panel transformation retains `engine_version` 0.23.0 so its original private digest remains reproducible. P1 uses versioned quality and window formats separately.

## Verification

```sh
export CIVIC_BIN="$PWD/bin" CIVIC_QUALITY_STORE="$PWD/$p/report" CIVIC_QUALITY_ID="$quality"
export CIVIC_WINDOW_RUN="$PWD/$p/operator" CIVIC_RESEARCH_POWER="$PWD/$p/power"
export CIVIC_RESEARCH_BASELINE="$PWD/$base" CIVIC_RESEARCH_WEATHER="$PWD/$p/weather"
export CIVIC_RESEARCH_ID=$(jq -er .dataset_sha256 "$base/query.json")
export CIVIC_RESEARCH_STORE="$PWD/$base/store" CIVIC_RESEARCH_RAW="$PWD/$base/raw"
go test -count=1 -timeout 10m ./internal/research ./integration ./cmd/civic-districts \
  ./cmd/civic-reanalysis -run 'Research|Isolate|Quality|District|Power'
python3 -B -m unittest discover -s scripts -p 'test_research*.py' -v
```

The report measures availability. Research design, any temporal holdout, external controls, labels, scoring and interpretation are independent tasks.
