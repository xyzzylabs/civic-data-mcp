# Municipal data across Catalonia

The built-in library has 15 city packs. [Barcelona](packs.md) remains the default for discovery. The 14 additional municipalities below have 78 reviewed releases. These include 64 municipal subsets of regional sources and 14 [NASA POWER model series](power.md). The separate grid report covers all 947 municipal seats. Each pack links to the publisher, selection query, access date, declared fields and SHA-256. Raw captures stay outside source control.

## Coverage by municipality

These counts describe the releases checked on 2026-12-23. Each school column counts distinct centre codes in that school year. Air sites have at least one published station-day-pollutant record in April 2025. XEMA directory counts include dismantled stations. The last column lists only codes with April observations. A dash means no corresponding release in the pack.

| Municipality | INE | Schools 2024/25 | Schools 2026/27 | Air sites | XEMA directory | April XEMA |
|---|---|---:|---:|---:|---:|---|
| [Badalona](../internal/packs/catalonia/badalona.json) | `08015` | 116 | 116 | 1 | 2 | WU |
| [Girona](../internal/packs/catalonia/girona.json) | `17079` | 84 | 84 | 1 | 2 | XJ |
| [Granollers](../internal/packs/catalonia/granollers.json) | `08096` | 48 | 49 | 1 | 1 | YM |
| [L'Hospitalet de Llobregat](../internal/packs/catalonia/l-hospitalet-de-llobregat.json) | `08101` | 130 | 130 | 1 | — | — |
| [Lleida](../internal/packs/catalonia/lleida.json) | `25120` | 115 | 117 | 1 | 5 | VK, YJ |
| [Mataró](../internal/packs/catalonia/mataro.json) | `08121` | 76 | 75 | 1 | 1 | — |
| [Olot](../internal/packs/catalonia/olot.json) | `17114` | 28 | 29 | — | 2 | YB |
| [Reus](../internal/packs/catalonia/reus.json) | `43123` | 76 | 75 | 1 | — | — |
| [Sabadell](../internal/packs/catalonia/sabadell.json) | `08187` | 134 | 132 | 1 | 1 | XF |
| [Sant Cugat del Vallès](../internal/packs/catalonia/sant-cugat-del-valles.json) | `08205` | 70 | 74 | 1 | 1 | XV |
| [Tarragona](../internal/packs/catalonia/tarragona.json) | `43148` | 89 | 88 | 4 | 1 | XE |
| [Terrassa](../internal/packs/catalonia/terrassa.json) | `08279` | 126 | 124 | 1 | 1 | YK |
| [Vic](../internal/packs/catalonia/vic.json) | `08298` | 33 | 34 | 1 | 2 | XO |
| [Vilanova i la Geltrú](../internal/packs/catalonia/vilanova-i-la-geltru.json) | `08307` | 38 | 39 | 1 | 1 | YR |
| **Total outside Barcelona** | | **1,163** | **1,166** | **16** | **20** | **12 stations** |

## Select and install

Run these examples from the checkout after [building](../README.md#run-a-two-hour-example). The same tool arguments work over stdio. The network stays off until the operator supplies `-online`.

```sh
store=$(mktemp -d)
echo '{}' | bin/civic -store "$store" list_cities
echo '{"city":"Girona"}' | bin/civic -store "$store" discover_sources
echo '{"city":"Girona"}' | bin/civic -store "$store" discover_sources |
  jq -c '.matches[] | {source_key}' |
  while read -r request; do
    echo "$request" | bin/civic -store "$store" -online prepare_dataset || exit 1
  done
```

Repeat with any listed name. These 14 packs each fit within a single discovery page. For larger packs follow `next_cursor` before installing anything. Each key is globally unique. To limit installation to just one municipality, start either executable with `-pack internal/packs/catalonia/girona.json`. A pack limits acquisition only. For complete isolation, use separate stores.

## Inspect and map

```sh
echo '{"city":"Girona","query":"escoles","language":"ca","edition_year":"2024"}' |
  bin/civic -store "$store" search_datasets
echo '{"question":"map schools in Girona 2024"}' |
  bin/civic -store "$store" plan_query |
  jq -e 'select(.status=="ready" and .tool=="get_geojson") | .map_arguments + {limit:100}' |
  bin/civic -store "$store" get_geojson
echo '{"city":"Girona","query":"Girona - Bombers"}' |
  bin/civic -store "$store" resolve_place
```

Use `next_cursor` when a map has more than one page. For a circle, supply `lat`, `lon` and `radius_m` together. See [places](places.md). Name search uses record labels and stable source IDs. Street addresses and district boundaries currently require the Barcelona references. For schools, pass `year` in `resolve_place` or `plan_query` and `edition_year` in catalogue queries. The value identifies the starting year of the edition. An omitted year may leave more than one valid choice.

## Inspect observations

```sh
echo '{"city":"girona","question":"weather in April 2025"}' |
  bin/civic -store "$store" plan_query |
  jq -e 'select(.status=="ready" and .tool=="get_weather_coverage") | .weather_arguments' |
  bin/civic -store "$store" get_weather_coverage
echo '{"city":"girona","question":"air quality in April 2025"}' |
  bin/civic -store "$store" plan_query |
  jq -e 'select(.status=="ready" and .tool=="query_data") | .data_arguments + {limit:2}' |
  bin/civic -store "$store" query_data
```

## Join air, weather and school locations

Install the Vic pack using the [installation loop](#select-and-install) with `"city":"Vic"`. This query uses four of its six releases. The [example request](../examples/vic-join.json) searches within 500 m of school code `08031034` and compares sites up to 1,000 m apart. The planner selects Institut Jaume Callís from the 2024/25 school directory, the air capture, station XO and the XEMA directory.

```sh
work=$(mktemp -d)
bin/civic -store "$store" plan_query < examples/vic-join.json > "$work/plan.json"
jq -e 'select(.status=="ready" and .tool=="join_sources") | .arguments' "$work/plan.json" |
  bin/civic -store "$store" join_sources > "$work/page.json"
jq '{city,joint_buckets,joint_with_complete_weather,spatial_pairs}' "$work/page.json"
jq '.request + {cursor:.next_cursor}' "$work/page.json" |
  bin/civic -store "$store" join_sources > "$work/last.json"
jq '.rows[] | select(.paired_air_ids) |
    {start,paired_air_ids,complete_hours:.cells[1].metrics.complete_hours}' "$work/last.json"
jq '{evidence_id}' "$work/last.json" |
  bin/civic -store "$store" get_evidence > "$work/receipt.json"
```

The first page reports whole-window counts. The second page shows the three matching dates at the end of April. Use the same arguments over MCP. The [planner](planner.md#join-municipal-sources) accepts names and exact single-column point keys, including leading zeroes. A named school or station used as the search centre adds its directory to the plan. [Evidence ZIPs](versions.md) preserve the numeric centre, captured sources, station, filters and computed page. Retain the plan to explain the choice of centre.

To restrict this example to NO₂, run the following against the first page. The filter uses the zero-based air layer index in this example. The Vic file has 715 numeric NO₂ slots and five empty slots.

```sh
jq '.request + {where:[{layer:0,column:"contaminant",equals:"NO2"}]}' "$work/page.json" |
  bin/civic -store "$store" join_sources |
  jq '.layers[0].window'
```

## April 2025 checks

These results use the 64 regional releases in the table above and the [source conventions](#source-boundaries). Each request stays within one municipality. A school provides a fixed reference point. The September–August convention selects the 2024/25 directory for April 2025 without inferring school hours or attendance.

- **Site pairs.** At an inclusive 1,000 m threshold, 372 school–air pairs and 176 school–XEMA directory pairs were found across the 14 cities. Restricting the directory to stations with April observations leaves 109 school–XEMA pairs. These counts refer to distinct pairs of codes. A school can be close to multiple sites.
- **Calendar dates.** In ten cities, 28–30 April had at least one numeric air slot and at least one XEMA hour with both temperature and precipitation. The three dates contained 22, 24 and 2 such hours per station. The dates count once per city even for Lleida, where VK and YJ must be queried separately. Sabadell had two additional precipitation-only hours on 4 April. This gives four joint dates there under the default either-variable rule.
- **Nearby stations with shared dates.** Of the 16 air sites and 12 reporting XEMA stations, the following two pairs met the 1 km threshold within a city. Both had the same three shared dates. Distances are approximate straight-line distances between published points.

| Municipality | Air EOI | XEMA | Distance | Dates |
|---|---|---|---:|---|
| Vic | `08298008` | `XO` | 13.76 m | 28–30 April |
| Tarragona | `43148022` | `XE` | 29.14 m | 28–30 April |

Girona illustrates the distinction between time and place. Its two measurement sites had three common dates but were approximately 1,111 m apart. A 1 km pair request reports zero nearby matches. Reus, L'Hospitalet de Llobregat and Mataró support air observations without April XEMA. Olot supports XEMA without the April air table. A missing capture does not establish that a city lacks monitoring.

See [join semantics](joins.md#municipal-joins) for cell counts, coordinate rules and exclusions. Cross-city joins and transfers of Barcelona bike, noise, road or district semantics to municipal profiles are unsupported.

## Source boundaries

All four catalogues below were accessed on 2026-12-23.

- [Annual education centre directory](https://analisi.transparenciacatalunya.cat/d/kvmv-ahh4). Projected eight fields without contacts. Membership follows the source's five-digit `codi_municipi`, preserving leading zeroes. The six-digit alternative disagreed on some records. The code is a registry assignment, not a polygon test. Repeated centre codes can be compared across editions. The `curs` column changes every year and coordinate precision varies. A changed row alone cannot establish that a school moved, opened or closed.
- [XVPCA air quality](https://analisi.transparenciacatalunya.cat/d/tasf-thgu). April 2025 covers 13 municipalities and 2,970 records from 99 station and pollutant pairs. Keep `h01` through `h24`, pollutant and unit together. Of 71,280 cells, 2,127 were empty, including 14 entirely empty rows. No conversion to UTC, quality classification or interpolation is applied. The source date is a calendar label. Olot has no April air capture in this selection.
- [XEMA station metadata](https://analisi.transparenciacatalunya.cat/d/yqwd-vj5e). This directory uses its own municipal field encoding. Station IDs, municipality names and reporting records were checked separately. For example, Mataró station YV started in June 2025 and is absent from the April observations. Directory status alone cannot establish historical availability.
- [XEMA measurements](https://analisi.transparenciacatalunya.cat/d/nzvn-apee). For 11 municipalities the captures contain 34,534 half-hour records for temperature and precipitation. The same [quality rules as Barcelona](spatial.md#april-xema-check) require two SH slots with a V flag per variable per elapsed hour. Each of the 12 stations had only 48 of 720 hours complete for both variables, all from 28 April 02:00 through 30 April 02:00 CEST, end exclusive. Sabadell had two more hours with precipitation alone. Missing flags or readings cannot be counted as dry hours. Local time uses Europe/Madrid and the query boundaries are UTC.

## Verify

Run `go test ./...` for synthetic cases and local client/server checks. Set `CIVIC_CATALONIA_STORE` to a store containing the 78 releases to run the real pin, place and plan tests. Set `CIVIC_MIXED_STORE` to a store containing the 61 Barcelona entries plus those releases to check city isolation, ambiguity, school diffs, raw data, maps and a portable XEMA replay over CLI and MCP.

With the 78 releases installed, run the following from the checkout to check the city matrix, daily coverage, filters, planner, CLI and stdio parity, rejection paths and portable join replay.

```sh
CIVIC_CATALONIA_STORE="$store" go test -count=1 -run 'Municipal|CataloniaJoins' ./internal/... ./integration
```
