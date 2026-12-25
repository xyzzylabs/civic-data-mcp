# Plan a local query

`plan_query` turns a short question or an explicit source list into arguments
for one local tool. It reads installed manifests and any needed place
references. It never fetches a source or executes the proposed analysis.
Run the proposed tool to verify the selected source bytes. Measurement and
table tools issue receipts. A map carries the input snapshot ID.

For a ready plan, [review and execute it](workflows.md#review-before-execution) with the returned `plan_id`. For a direct summary with the reader result and source references, use [`answer_query`](workflows.md#get-an-answer).

## Choose a reader

| Distribution | Requirement | If the reader is unavailable |
| --- | --- | --- |
| Full | Use a [profile](local-readiness.md#start-with-a-small-tool-list) containing the target tool. | `profile_required` means the operator must change profiles. |
| Universal | Enable `planner` and the provider that runs the query against the [same store](modules.md#assign-stores). | `tool_required` means the tool is missing or uses another store. |

For a municipal join, select the city pack and enable `spatial` alongside `planner`. Check the installed snapshots separately. A blocked plan has no executable arguments. The operator controls the server configuration.

## Plan a mobility read

After [local import](mobility.md), use a single topic and inspect `status`, `issues` and `assumptions`. A ready result supplies `tool` and `mobility_arguments`. The [example](local-readiness.md#from-a-question-to-a-verified-page) runs the plan and verifies the returned receipt.

| Reader | Request |
|---|---|
| District trips | `{"question":"viajes entre distritos","language":"es","date":"2024-04-01"}` |
| Current traffic | `{"question":"пробки в октябре 2024","language":"ru","road_clock":"Europe/Madrid"}` |
| Travel times | `{"question":"ITINERARIS","month":"2024-06","road_clock":"Europe/Madrid"}` |
| Gauge profiles | `{"question":"perfils d’aforament","language":"ca","month":"2024-04"}` |

For a single city release, the planner can infer a unique installed edition. A whole month or year cannot be answered with one daily file. Prefer a complete MITMS file to a prefix for the same date and municipality. To inspect an incomplete sample, explicitly pin its ID in `snapshot_ids`. Ambiguous revisions require a pin. No traffic timezone is inferred. Root tables keep the existing native join planner. The nested readers do not authorize a new cross-source join.

## Try a district

Set `store` to the directory holding the imported Barcelona snapshots.
This example needs April 2025 noise, Bicing, their monthly location
references and the district polygons. The same JSON works over MCP.

```sh
plan=$(echo '{"question":"noise and bikes in April 2025","place":"Eixample"}' |
  bin/civic -store "$store" plan_query)
echo "$plan" | jq '{status,tool,sources,assumptions,issues}'
if echo "$plan" | jq -e '.status == "ready" and .tool == "join_sources"' >/dev/null
then
  echo "$plan" | jq '.arguments' |
    bin/civic -store "$store" join_sources |
    jq '{buckets,joint_buckets,layers,evidence_id}'
fi
```

Read `status` before following the plan. Pass exactly the argument object for
the returned `tool`.

| Tool | Field on a ready plan | Result |
| --- | --- | --- |
| `join_sources` | `arguments` | Aligned observations or a spatial inventory in one city |
| `query_data` | `data_arguments` | A page of source records, optionally filtered by date |
| `get_geojson` | `map_arguments` | Locations from one mapped point table |
| `get_weather_coverage` | `weather_arguments` | Hourly coverage per XEMA station or for a NASA POWER model series |

A `blocked` plan has no executable arguments. Each issue
gives a stable `code`, the input `field`, a message and any available
`choices`. For example, `traffic` may mean road states or travel times.
Use `datasets` to specify `road traffic`, then pass `road_clock` if the
local wall-clock assumption is appropriate.

## Choose a city

Select the [city metadata](modules.md#select-regional-metadata) at startup and [prepare the releases](packs.md) in the store used by the planner and reader. A city name in the question, an explicit `city`, an exact dataset
ID or a pinned snapshot can identify the municipality. Accents, hyphens
and apostrophes normalize to the same city slug. For example, `Mataró`
matches `mataro`, and `L'Hospitalet de Llobregat` matches
`l-hospitalet-de-llobregat`. Conflicting cities block a plan. If several
city profiles share an alias, choose one city or a specific snapshot.

| Request | Expected tool with the relevant local edition |
| --- | --- |
| `{"question":"weather stations in Girona"}` | `query_data` |
| `{"question":"mapa de centres educatius a Mataró 2024","language":"ca"}` | `get_geojson` |
| `{"question":"centros educativos en Sabadell","year":"2026","language":"es"}` | `query_data` |
| `{"question":"weather in Lleida in April 2025"}` | `get_weather_coverage` |
| `{"city":"girona","datasets":["air quality"],"month":"2025-04"}` | `query_data` |

For school directories, pass the **starting year** of the academic year.
Select 2024 for 2024/25, or 2026 for 2026/27. The year identifies a
directory edition. It does not imply year-round operation of any school.
An ambiguous edition returns the available years or snapshot IDs.
For monthly air quality extracts, choose an installed month. A single
April export cannot satisfy a full-year request.

Use `map`, `mapa`, `карта`, or `"grain":"snapshot"` for a mapped table.
A circle on a single point directory also routes to the map. A place name
resolves against the selected table and edition. Supply the centre directly
when using a location from a different reference. A map cannot apply a date
filter to individual rows.

```sh
plan=$(echo '{"question":"schools in Girona 2024","lat":41.98,"lon":2.82,"radius_m":500}' |
  bin/civic -store "$store" plan_query)
echo "$plan" | jq '{status,tool,sources,issues}'
if echo "$plan" | jq -e '.status == "ready" and .tool == "get_geojson"' >/dev/null
then
  echo "$plan" | jq '.map_arguments' | bin/civic -store "$store" get_geojson
fi
```

## Join municipal sources

Install the corresponding [Catalonia releases](catalonia.md). For example,
this request selects Girona's April 2025 air quality and XEMA observations,
the school directory for 2024/25 and the same city's station directory.

```sh
echo '{"city":"girona","datasets":["schools","air quality","weather"],
       "month":"2025-04","pair_radius_m":1000}' |
  bin/civic -store "$store" plan_query |
  jq -e 'select(.status=="ready" and .tool=="join_sources") | .arguments' |
  bin/civic -store "$store" join_sources
```

- `pair_radius_m` compares sites across at least two point layers. Choose
  from schools, air sites and XEMA stations. Pairs are reported separately
  from layer totals. To restrict each layer to a circle, supply `radius_m`
  with `lat` and `lon` or a named `place`. Distances range from 1 to 10,000
  metres. A circle and a pair threshold can be combined.
- Monthly air and XEMA plans accept a school name or exact school code in
  `place`. The matched directory joins the selected inputs. Keep leading
  zeroes when using a code. See the [Vic example](catalonia.md#join-air-weather-and-school-locations).
- An unfiltered XEMA request for one month returns
  `get_weather_coverage` for all stations. A join uses one station. The
  planner selects it when a capture has one code. For Lleida, provide
  `"weather_station":"VK"` or `"weather_station":"YJ"`. A spatial XEMA
  join automatically adds the same city's station directory.
- A monthly air quality query by itself returns the raw table. Request
  `"grain":"day"` or add a circle or another layer to align observations.
  Air joins default to local dates. Hourly air alignment is blocked because
  the slot clock is unverified. XEMA can still be queried hourly on its own.
- In a monthly join the planner chooses a school edition using September
  through August as a directory selection convention. The selected points
  supply spatial context only. A school layer needs a circle or a pair
  threshold. Use `"grain":"snapshot"` for a site inventory without
  temporal observations.
- Select one municipality per request. Barcelona district codes, Bicing
  and `road_clock` require native Barcelona sources. Outside Barcelona,
  `include_context` is available only with an explicit POWER layer.

| Goal | Request |
| --- | --- |
| Calendar days with air and weather | `{"question":"air quality and weather in Girona April 2025"}` |
| Air observations around a named school | `{"city":"girona","datasets":["schools","air"],"month":"2025-04","place":"Escola Eiximenis","radius_m":1500}` |
| Schools and nearby XEMA directory sites | `{"question":"schools and weather stations in Olot 2024","pair_radius_m":500}` |
| Hourly station in a circle | `{"question":"weather in Olot April 2025","lat":42.18,"lon":2.49,"radius_m":5000}` |

## Plan NASA POWER

Choose `NASA POWER` explicitly or supply an exact ID such as
`pack:girona:power`. The planner keeps existing station aliases, including
`weather`. It never falls back to model output when an XEMA capture is
missing. A question such as `погода NASA в Жироне в апреле 2025` selects
the model. Use `city` to disambiguate shared aliases.

A single model and month at hourly resolution return `get_weather_coverage`.
Pass the plan's `weather_arguments` unchanged. The `reanalysis` object
identifies the municipal query point and series digest. Nearby cities can
share values. In `plan_query` and `join_sources`, omit `weather_station`
for POWER alone. When adding XEMA, use a station code from the XEMA capture.

An explicit `day` or `month` grain or another selected dataset routes to
`join_sources`. For example, the following query aligns the Reus model
with daily air quality using Europe/Madrid calendar dates.

```sh
echo '{"city":"reus","datasets":["air","NASA POWER"],"month":"2025-04"}' |
  bin/civic -store "$store" plan_query |
  jq -e 'select(.status=="ready" and .tool=="join_sources") | .arguments' |
  bin/civic -store "$store" join_sources |
  jq '{city,buckets,joint_buckets,joint_with_complete_weather,evidence_id}'
```

- In a spatial join, add `"include_context":true` and choose another layer
  with usable geometry. POWER receives `scope: "time_only"`. Its reference
  coordinate never enters the circle, district, inventory or proximity
  calculation. The planner includes XEMA station geometry when combining
  POWER with XEMA in an area.
- In Barcelona, the same model can accompany native sources. For example,
  `{"city":"barcelona","datasets":["NASA POWER","noise"],"month":"2025-04","district":"02","include_context":true}`
  applies the district filter to the noise observations.
- Each one-hour POWER precipitation rate contributes the corresponding
  amount in millimetres. Divide `precipitation_hundredths_mm` by 100 for
  the total over hours with values. Missing precipitation stays unknown.
  With POWER, `joint_with_complete_weather` requires at least one complete
  hour per selected hourly weather layer within each joint bucket. Use
  hourly buckets to require the same hour across sources.

## Supported requests

| Goal | Arguments |
| --- | --- |
| Road sections in a district | `{"question":"estado del tráfico en abril de 2025","language":"es","district":"02","road_clock":"Europe/Madrid"}` |
| Bicing and noise in a circle | `{"question":"soroll i bicicletes a l’abril de 2025","language":"ca","lat":41.387,"lon":2.17,"radius_m":500}` |
| Named point using local place references | `{"question":"noise near Sagrada Família in April 2025","radius_m":500}` |
| Port weather as time-only context | `{"datasets":["noise","port weather"],"month":"2025-04","district":"01","include_context":true}` |
| XEMA and municipal daily data | `{"datasets":["XEMA","daily weather"],"month":"2025-04","weather_station":"D5"}` |
| Annual data | `{"datasets":["concerts"],"year":"2024"}` |
| Inventory intersecting a circle | `{"datasets":["road geometry"],"grain":"snapshot","lat":41.387,"lon":2.17,"radius_m":500}` |
| Prepared [XEMA example table](../examples/xema-points.json) | `{"city":"barcelona","question":"punts XEMA","language":"ca"}` |

The parser uses complete catalogue aliases, names and IDs. It recognizes
English, Spanish, Catalan and Russian aliases for registered sources. Omit `language` to search all dictionaries. Use
`datasets` for exact topic control, `city` to restrict pack aliases and
`snapshot_ids` to pin one revision per source or dependency. Unknown
words, incompatible periods, missing references and ambiguous selections
can block planning. Prefer explicit fields for complex names and remove
unrecognized phrases. Period comparisons require an explicit
[compare_periods request](comparison.md).

## How to interpret a plan

- A calendar query covers one whole month or a whole year. Monthly
  editions cannot stand in for a year. No clock or station is inferred for
  a source that needs an explicit choice.
- Bicing means availability by default. Area queries add observed station
  positions, dated noise installations, road geometry or same-year counter
  sites as appropriate. A named point requires `radius_m`. District names
  require the installed boundary table. Historical applicability of any
  reference geometry may be uncertain.
- `include_context` permits time-only observations outside the requested
  area. For Barcelona XEMA or daily weather it permits omitting the station geometry.
  A selected station outside an area may yield no matching observations
  when spatial filtering is active.
- Coarser sources remain separate. Daily records cannot establish hourly
  coverage. Whole-file sources still need a row-level period check.
  See [alignment and exclusion rules](joins.md).
- For identical noise input bytes, the planner prefers the energy index,
  then extrema, then reporting presence. Different revisions require a
  pin. The returned source IDs identify the exact proposed inputs.
- A single generic pack table supports a raw page or a literal year or
  month prefix on a declared date column. The planner does not infer a
  time zone, a spatial join or a measure from column names.

Run `CIVIC_PLAN_STORE="$store" go test -count=1 -v -run '^TestPlan' ./internal/service`
to exercise the captured Barcelona editions, including the XEMA example
reimported in a temporary directory. Leave the variable unset for the
self-contained synthetic checks.

Set `CIVIC_CATALONIA_STORE` to a store with the pinned city packs and run
`go test -count=1 -v -run '^TestPlanCatalonia' ./internal/service`
to exercise single-source and join plans through the registered tools.

Set `CIVIC_POWER_STORE` to the combined April 2025 store with all 15 POWER
releases, municipal captures and native Barcelona data. Run
`go test -count=1 -v -run '^TestPlanPower' ./internal/service` to check
coverage routing, spatial restrictions, joins and evidence replay.
