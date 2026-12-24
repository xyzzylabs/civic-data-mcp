# Join sources by time and place

For raw rows from `capture_portal`, see [portal field detection and joins](portal-joins.md).

`join_sources` returns one row per time interval with one cell per input.
It aggregates each source independently first. Three traffic records and
five noise monitors in one hour still contribute three and five observations.
A shared interval alone cannot establish that two events were simultaneous.

## Municipal joins

Use the [Vic walkthrough](catalonia.md#join-air-weather-and-school-locations) for an executable example with a circle, proximity pairs, daily readings and evidence. The following rules apply to the 14 reviewed municipal packs outside Barcelona.

- Pass local `snapshot_ids` from one municipality, one edition per kind. Regional tables and station measurements require the reviewed profiles and pins. The POWER adapter also supports verified capture revisions. The city follows the selected IDs. Output layers preserve the input order.
- `radius_m` selects points inside a fixed circle. Supply `lat` and `lon`, or resolve `place` through `plan_query` first. The regional bounds are 40–43.5° N and greater than 0 through 4° E. Membership follows the source, without a municipal boundary test.
- `pair_radius_m` compares distinct points between each pair of location layers after any circle and literal filters. Both distances are inclusive, from 1 to 10,000 m, using a local equirectangular approximation. The pair threshold leaves time series totals unchanged. Combine the two distances when needed.
- `grain:"snapshot"` requires a circle or pair radius and accepts schools, distinct air sites and the XEMA station directory. It ignores observation dates. Without XEMA measurements, the directory includes historical and dismantled sites.
- For timed queries, air uses calendar days or coarser intervals. No clock is assigned to `h01` through `h24`. Only station-date-pollutant rows with at least one numeric value count as `records`. See `numeric_slots`, `empty_slots` and `rows_without_values` for missingness. Ranges stay separate by EOI, magnitude, pollutant and native unit. Use `where` on native air columns or school fields such as `codi_centre`.
- XEMA supports elapsed hours or coarser intervals. Select one `weather_station` from the capture. A spatial request requires the same city's `xema-stations` snapshot. The exact station key locates the observations. The directory window counts all retained points, while proximity pairs use the selected station. XEMA records count hours with either usable variable. `complete_hours` requires both.
- [NASA POWER](power.md) provides hourly model context. Omit `weather_station` for POWER alone. With a circle or pair radius, use `include_context:true` and supply geometry from another layer. Model coordinates never count as sites or pairs.
- Schools need a circle or pair threshold. For timed queries the entire window must fit one school directory edition under the September–August convention. Schools and directories have null time cells.
- `joint_buckets` counts time intervals with usable records in every observation layer. `joint_with_complete_weather` also requires an hour with both variables for each selected hourly weather layer. Use hourly buckets to require coincident hours. Neither count implies observations throughout that interval.
- `spatial_pairs` reports zero-based layer indexes, distinct pair counts, matched counts on each side and at most 20 nearest examples per group. Only the air–XEMA group and its examples report their own `joint_buckets`. The group counts a bucket once across all nearby sites. `rows[].paired_air_ids` lists the contributing EOIs when present. A shared date supplies no evidence of hourly coincidence, personal exposure or a causal link.
- Barcelona districts and `road_clock` do not apply here. Only POWER accepts `include_context` in municipal joins.

## Try a Barcelona circle

Import the [road data and section reference](sources.md). Run from the
checkout with `store` set to the private store directory. `search_datasets`
can return multiple pins for the same road geometry. This example selects
one only when the matching local copies have identical source bytes.

```sh
find_edition() {
  jq -cn --arg query "$1" '{query:$query,language:"en",limit:20}' |
    bin/civic -store "$store" search_datasets |
    jq -er --arg parser "$2" --arg month "$3" '
      [.matches[].editions[] | select(.parser==$parser and .month==$month)] |
      if (map(.sha256)|unique|length)==1 then .[0].snapshot_id
      else error("select the desired edition explicitly") end'
}

traffic=$(find_edition "road traffic" native-traffic/v1 2025-04)
roads=$(find_edition "road geometry" native-road-map/v1 "")
work=$(mktemp -d)
jq -n --arg traffic "$traffic" --arg roads "$roads" '{
  snapshot_ids:[$traffic,$roads],grain:"hour",timezone:"Europe/Madrid",
  start:"2025-04-01T00:00:00+02:00",end:"2025-05-01T00:00:00+02:00",
  lat:41.387,lon:2.17,radius_m:500,road_clock:"Europe/Madrid"
}' > "$work/join.json"
bin/civic -store "$store" join_sources < "$work/join.json" > "$work/page.json"
jq '{buckets,joint_buckets,layers,first:.rows[0]}' "$work/page.json"
jq '{evidence_id}' "$work/page.json" |
  bin/civic -store "$store" get_evidence > "$work/receipt.json"
```

For the April 2025 [captured edition](../internal/tabular/editions.go),
21 section geometries intersect the circle. They have 60,900 state records
in 587 of 720 hours. Another 14,500 rows have no matching section key.
The result assumes Barcelona local time for the road timestamps.
Source files were captured on 2026-12-18.

Choose a district by supplying the boundaries and omitting the circle.

```sh
districts=$(find_edition "districts" native-districts/v1 "")
jq --arg districts "$districts" '
  del(.lat,.lon,.radius_m) | .district="01" | .grain="day" |
  .snapshot_ids+=[$districts]' "$work/join.json" |
  bin/civic -store "$store" join_sources |
  jq '{buckets,joint_buckets,layers}'
```

MCP takes the same object. Supply up to 14 distinct `snapshot_ids`. IDs
in `get_evidence` follow the original order, including reference sources.
The first ID is the primary receipt source. The rest are `additional_sources`.

## Reading the result

- Use local RFC3339 offsets at both boundaries. `[start,end)` includes the
  start. Align to a whole `hour`, `day`, `month` or `year` in Europe/Madrid.
  Hours advance in elapsed time. Days follow the calendar across DST.
- `rows[].cells` follows `layers` and the request order. `records` counts
  matching observations. `metrics` and `ranges` retain their own units.
  A zero record count means no matches in the capture. Missing measurements
  remain unknown. `joint_buckets` counts intervals with a record in every
  aligned layer across the entire window, including selected time-only layers.
- A null cell marks a static reference or a source with coarser resolution.
  `coarser_intervals` reports the latter once per native interval, with
  full extents even for a partial overlap. No monthly totals are allocated
  to individual days. At least one timed layer must support the requested grain.
- `layers[].window` counts matching records once per request. A multi-day
  listing can match several buckets. Do not sum those counts across buckets.
  Reference tables have no timeline. The first 32 matching `reference_keys`
  from native lookup tables retain literal source formatting for `query_data`.
  Bicing positions and noise equipment report monthly ID counts. Their
  locations are applied to the paired observations.
- `filtered`, `undated`, `outside_window`, `unlocated` and `outside_area`
  show exclusions. `unmatched_key` is a diagnostic. Records without matching
  geometry cannot enter an area result, but can contribute to temporal counts.
  A regional air key miss retains the municipal record.
- Use `where` for up to six literal column filters on native observation
  layers. For electricity as the first layer, pass
  `"where":[{"layer":0,"column":"Codi_Postal","equals":"08001"}]`.
  Multiple filters are combined with AND. Check fields via `describe_dataset`.
- Request pages of 1–20 buckets. Pass `next_cursor` as `cursor` with
  unchanged arguments. Each page recomputes the window and verifies inputs.
  Limits are 800 buckets, two calendar years, 384 MiB of source bytes and
  1,316 bytes of normalized arguments excluding the cursor.

## Barcelona geographic and temporal rules

Omit the area for a time-only query. A WGS84 circle uses `lat`, `lon` and
`radius_m` (1–10,000). A district uses `district` (`01`–`10`) and a district
snapshot. Points and segments touching the boundary count. Distance uses
a local equirectangular approximation. A road crossing two districts may
count in both. The historical accuracy of reference geometry is unverified.
Set `include_context:true` to explicitly retain sources without a suitable
geographic link as `time_only` context when selecting an area.

| Data | Resolution and matching rules |
|---|---|
| Traffic states | Hour. Set `road_clock` to `Europe/Madrid` to assume local timestamps. Ambiguous and nonexistent clock hours are excluded. Link `idTram` to `Tram` and test the full polyline. Count state codes separately, including code 0. |
| Itinerary travel | Same clock opt-in. Time only. The section ID namespace is unverified. `temps_actual` covers available, nonnegative source values in native units. |
| Gauges | Month and day type. Match gauge IDs after trimming whitespace within a single year. Keep leading zeros. Missing IMD values are counted separately. |
| Air | Municipal day labels, with counts of nonempty V slots. Hour numbering is unverified. The regional aggregate matches the same month, padded station EOI and pollutant code. It supplies counts only. |
| Power and incidents | Day by postal code and native energy band, or month by reported incident district. Energy values stay in source units. Postal codes have no inferred district or radius. Incidents have no point coordinates. |
| Port | Passenger and vessel statistics by month, including calls and tonnage. Service and arrival months are independent source labels. |
| Agendas, festivals, cultural listings | Overlap of published dates. Include the named last day. A missing end covers only the start. Skip missing starts, estimates and reversed ranges. Start-filtered exports can miss ongoing listings. Repeats and listings do not establish occurrences. Use coordinates where supplied. |
| Holidays and league | All-day dates with exclusive iCalendar end. Municipal iCalendar covers 2026–27 only. Convert published UTC match starts to local hours. Include away fixtures unless filtered. No inferred venue coordinates. |
| Annual cultural indicators | Year, with point locations for the large auditoriums. Values have different indicator meanings. Count source records separately. |
| [Bicing](bicing.md) and [noise](spatial.md) | Station-hours and monitor-hours. Supply the same month's position history and equipment register for an area. Use position as of each update and latest fresh known stock per station-hour. Missing latest stocks are excluded from the sum. Noise ranges distinguish minutes from complete hourly LAeq. |
| [Weather](spatial.md) | Choose `weather_station` D5, X4 or X8 with XEMA or daily weather. Add the station directory to filter the station by location. The optional XEMA dictionary checks variables 32 and 35. Port weather is external context. Precipitation sums use tenths of mm for XEMA, thousandths for the port and hundredths for [NASA POWER](power.md). Daily TM and PPT stay on the published date. |

For a spatial inventory without dates, use `grain:"snapshot"` with an area
and supply districts, section geometry, gauge sites, stations, agendas,
cultural listing locations or auditoriums. Even undated records can appear.
Catalogue metadata, textual addresses and unverified venue names supply no
additional geometry or timing. Use the [source guide](sources.md) for the
registered URLs, capture caveats and separation of calendar references.
