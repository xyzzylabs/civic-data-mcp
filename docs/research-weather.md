# Barcelona observed weather, 2024–2025

The private P1 table keeps XEMA, Dispensari and their individual quality signals separate. The [original strict counts](research-coverage.md) remain unchanged. The new daily check supports retrospective sensitivity analysis. A day can agree even if the rain fell at a different hour. The check uses later data from the same UTC day and would leak future information in a forecasting task.

## What was available

Each count requires both temperature and precipitation at the same station. The last column also requires some noise and Bicing reporting somewhere in the city, using the original P0 gaps. These are elapsed hours. This table establishes neither local co-location nor full reporting by either sensor network.

| Availability rule | 2024 | 2025 | Total | With both P0 networks |
|---|---:|---:|---:|---:|
| All three XEMA stations, validated only | 54 | 3,950 | 4,004 | 3,018 |
| All three XEMA stations, validated or daily consistent | 7,848 | 7,167 | 15,015 | 13,954 |
| At least one such XEMA station | 8,520 | 8,544 | 17,064 | 15,991 |
| Dispensari, six complete ten-minute intervals | 0 | 7,859 | 7,859 | 6,853 |
| At least one checked XEMA station or Dispensari | 8,520 | 8,688 | 17,208 | 16,135 |
| At least one numeric pair from XEMA or Dispensari | 8,747 | 8,756 | 17,503 | 16,430 |
| All elapsed local hours | 8,784 | 8,760 | 17,544 | 16,471 |

The 11,011 additional all-station hours include 10,963 with at least one unflagged sample and 250 with at least one pending sample. The groups overlap. The original source flags remain unchanged. Even the numeric availability check leaves 41 hours without a complete pair. No temperatures or rain totals are interpolated, blended, inferred from daily totals or copied from another station.

## Reproduce offline

Use the original [P0 package](research.md) and P1 supplements together. Python 3.9+ with Europe/Madrid timezone data suffices. The input manifest binds the clock, P0 XEMA plan, strict hourly output, port source and supplementary responses. Preserve its SHA-256 separately. Choose a new output directory. Both the clock and the resulting files belong in the operator environment.

```sh
base=.local/research-2024-2025
p=.local/research-p1-2024-2025
work=$(mktemp -d)
pin=f0af09ffe19f789b7e6523e4f2d5ad2ab88c71991b4f05fe4d9b587e47248ce8
python3 -B scripts/research_weather.py "$base" "$p/weather" "$work/replay" --manifest-sha256 "$pin"
for file in hourly.csv daily_checks.csv monthly.csv summary.json; do
  cmp "$work/replay/$file" "$p/weather/$file" || exit 1
done
CIVIC_RESEARCH_BASELINE="$base" CIVIC_RESEARCH_WEATHER="$p/weather" \
  python3 -B scripts/test_research_weather.py -v
```

The operator table `weather/hourly.csv` joins to the [panel](research.md) by `hour_id`. Its UTC timestamps reveal dates. Use `xema_complete` to reproduce the three-station strict sample, `observed_complete` for the wider three-station sample or `observed_any` for at least one station. Station pairs are the least supported of their two variables. `*_quality` and the individual `*_flags` columns retain that distinction. Ordinary station values require validated or daily-consistent support. `*_numeric_*` columns additionally expose numeric-only pairs for auditing. Empty fields mean unknown.

`xema_wet` and `observed_wet` require all three precipitation series under the respective rule and indicate any positive rain. Temperature can be missing. The wider rain-only check finds 1,000 wet, 14,267 dry and 2,277 unknown hours. `port_*` fields remain station-specific. The `*_or_port` columns are availability indicators only. See `daily_checks.csv` for every station-day and variable, `monthly.csv` for local months and `summary.json` for annual totals, rights and output digests.

## Source and clock checks

**Meteocat.** The [XEMA measurements](https://analisi.transparenciacatalunya.cat/d/nzvn-apee) use the [variable dictionary](https://analisi.transparenciacatalunya.cat/resource/4fb2-n3yi.json) and [UTC interval starts and quality codes](https://apidocs.meteocat.gencat.cat/documentacio/dades-de-la-xema/). Each hour uses two distinct half-hours. Average variable 32 in °C and sum 35 in mm. Read the two flags in chronological order. V means valid, T pending, N rejected, U missing or blank and `-` absent. Rejected, malformed and negative rainfall samples cannot enter any tier. Two V samples preserve the strict reading independently of daily coverage.

For numeric observations lacking two V flags, require all 48 distinct usable slots on the same UTC day and a [daily XEMA statistic](https://analisi.transparenciacatalunya.cat/d/7bvh-jvq2) marked `Representatiu` with the expected unit. Compare the temperature mean to code 1000 within 0.05 °C, half the reporting precision, and match the rainfall sum to code 1300 exactly. The daily source summarizes the same network. Matching it cannot confer publisher validation.

The daily query returned 4,392 station-day statistics. A second query returned 288 half-hour samples for the outer UTC day fragments of 31 December 2023 and 31 December 2025. These support daily checks only. The panel still spans the two Europe/Madrid years. Of 2,196 station-days, 2,053 temperature series and 2,058 rainfall series agreed. Eight complete rain series disagreed and failed the daily check. Other exclusions came from incomplete samples or missing representative status. All links and both supplements were checked on 2026-12-23. The earlier April 2025 XEMA capture was accessed on 2026-12-18 and the other 23 months on 2026-12-23.

**Port of Barcelona.** The [Dispensari 2025 file](https://opendata.portdebarcelona.cat/es/dataset/estacio-meteorolgica-dispensari-bosch-i-alsina/resource/bad65a6a-5e3a-476d-92fc-39d4c1cfc0db) was accessed on 2026-12-18. Credit Autoritat Portuària de Barcelona, [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/). See the [clock rationale](port-weather.md) for the assumed interval ends. Keep exactly six readings ending at minutes 10 through 60. Average `TEM_Avg` and sum `PLU_Tot`. There is no publisher quality flag. The research reader excludes the entire commissioning hour with mixed cadence, recovering 517 complete February hours from 7 February 10:00 UTC. March through December reproduce the P0 complete and wet counts. No annual 2024 file was available in this package.
