# Compare indicators across territories

The `indicators` module reads [regional releases](catalonia.md), [saved portal catalogs](portal-catalog.md) and operator mappings in the selected store. The eight tools work offline with the same arguments in the CLI and MCP. Without regional packs, you can still match catalog entries and compare mapped tables.

Start with [`find_source`](find-source.md) to discover candidates for a question and check whether one can be selected. Use [semantic_catalog and audit_equivalence](semantics.md) to review source coverage, publisher evidence and actual matches. Use [`select_source`](source-selection.md) to choose among candidates with verified observations. Use [`source_history`](source-history.md) to review saved editions and track changes on shared keys. `list_indicators` includes descriptive records across pinned pack releases. A `descriptive_only` record can explain a field but cannot authorize a comparison. Pass `{"comparison_only":true}` for the numeric subset. The table below lists the metadata-based contracts. Installed air releases add pollutant-specific contracts.

## Check the definition first

Set `store` to your local snapshot store. For April 2025 weather, select the Girona and Barcelona packs and install both [POWER releases](power.md#check-a-city) before comparing. The first two calls also work without installed weather snapshots.

```sh
echo '{"city":"girona","month":"2025-04","indicator":"precipitation_mm"}' |
  bin/civic -store "$store" list_indicators

echo '{"source_key":"girona-power-2025-04","indicator":"precipitation_mm","cross_publisher_only":true}' |
  bin/civic -store "$store" match_indicators |
  jq '.rows[] | {source:.definition.source_key,match,reasons}'

echo '{"indicator":"precipitation_mm","baseline":{"source_key":"girona-power-2025-04"},"comparison":{"source_key":"barcelona-power-2025-04"},"min_overlap":720}' |
  bin/civic -store "$store" compare_territories |
  jq '{status,issues,joint_periods,rows,result_sha256}'
```

`list_indicators` accepts exact filters on `indicator`, `source_key`, `city`, `month` and `publisher`. Read `source_field`, `source_unit`, canonical `unit`, time window and method before selecting a pair. The `installed` flag reflects local metadata. Comparison checks the actual inputs.

`match_indicators` searches the other releases of the same indicator. An `equivalent_definition` requires matching origin, canonical unit, method, universe, territory level, quality policy, grain, clock and summary. A `related_only` result identifies a difference that blocks calculation. Check `same_input`, `same_window` and `reasons` separately. The cross-publisher filter requires two distinct normalized organization labels. Two names can describe the same upstream source.

| Pack indicator | Summary and scope |
|---|---|
| `temperature_c` | Mean of the common valid hours, in degrees Celsius. |
| `precipitation_mm` | Sum of hourly depths in mm. Each POWER rate in mm/h applies to one hour. |
| `school_centres` | Count of unique centre codes in a municipal directory for the same school year. Includes unlocated rows. Empty, duplicate, invalid or potentially truncated directories fail validation. This count cannot establish attendance or directory completeness. |

Weather releases cover a local calendar month. The engine aligns hours by UTC instant. XEMA requires two validated half-hours per variable. Select a `station` from `stations` on each side with multiple stations. Dispensari requires six unflagged ten-minute values and assumes UTC interval ends. POWER represents a model grid at the requested point. None gives a citywide average. The three weather methods stay separate.

## Compare station pollutants

The [XVPCA monthly CSV](https://analisi.transparenciacatalunya.cat/d/tasf-thgu) uses a row per station, date and pollutant with 24 published slots. The regional pack records the query, checksum and access date for each source. The April 2025 selection accessed on 2026-12-23 spans 13 municipalities. Activate the relevant packs and install the [monthly releases](catalonia.md#select-and-install) before requesting numeric comparisons.

```sh
echo '{"source_key":"girona-air-2025-04","comparison_only":true}' |
  bin/civic -store "$store" list_indicators | jq '.rows[] | {indicator,stations,source_unit,unit}'
echo '{"indicator":"no2","baseline":{"source_key":"girona-air-2025-04"},"comparison":{"source_key":"badalona-air-2025-04"}}' |
  bin/civic -store "$store" compare_territories | jq '{status,common_periods,joint_periods,rows}'
```

The reader verifies the municipal filter, calendar, code and pollutant name, row unit, station and unique keys against the pinned bytes. It rejects malformed values and possibly truncated queries. Only stations with a numeric observation for that pollutant are listed. Supply `station` on any side with several choices. The supported IDs are `no`, `no2`, `nox`, `co`, `so2`, `o3`, `h2s`, `pm1`, `pm25` and `pm10`. Availability varies.

Means use only matching `YYYY-MM-DD/h01` through `YYYY-MM-DD/h24` labels with values at both stations. Concentrations are expressed in µg/m³, including CO converted from mg/m³. Empty slots remain missing. Published labels do not establish the timezone, elapsed duration, quality flags or a citywide concentration. This reader cannot align these slots to weather instants. It accepts a CSV up to 4 MiB, an index up to 64 KiB and fewer than 5,000 rows per release.

## Read the comparison

`common_periods` counts overlapping calendar labels. `joint_periods` counts labels with usable measurements on both sides. Each side reports its coverage when scanned. The difference is comparison minus baseline over those joint periods only. Missing observations remain missing. There is no weighting by population.

* `completed` means both windows were fully usable and aligned.
* `partial` means the joint count met `min_overlap` (default 1, maximum 20,000) with gaps or unequal windows. A partial sum covers only the usable overlap.
* `blocked` returns empty rows and reasons in `issues`. Checks include incompatible methods, missing installations, repeated territory, shared pack input or station, identical paired POWER series, different school editions and insufficient overlap.

To audit the result, keep both definitions and the request. `joint_periods_sha256` hashes each ordered label followed by LF, using RFC 3339 UTC hours, calendar labels or school editions. `result_sha256` hashes the compact Go JSON response before adding that field.

## Look for the same dataset on another portal

Use `match_indicators` with `catalog_id`, `portal` and `dataset_id` from [search_portal_catalog](portal-catalog.md#search-an-installed-scan). This mode compares the selected entry against other portals in that index. Results link to their sources in `rows[].catalog`.

| Evidence | Rule |
|---|---|
| `shared_artifact` | Same snapshot, table or saved capture ID. A capture may cover only one sample. |
| `schema_candidate` | Identical sampled field names and declared types across at least three fields, plus a shared significant title token. |
| `title_candidate` | Same normalized title with a significant token, or at least two shared significant tokens covering 60% of the union. |

A catalog match can help locate related releases. Verify the publisher, units, clock, population and collection method before mapping them. Portal identity alone cannot establish independence. Both discovery tools accept `limit` (1–20) and `offset`. Follow `next_offset` for another page. Each index can contain up to 4,096 entries.

## Map reviewed CSV or Parquet tables

Operators can create `indicator-catalog.json` in the store root. MCP requests cannot specify a file path. Reference an installed, streamable [local table](scaling.md#read-and-write-parquet) by its 64-character ID. The following template shows the fields for monthly regional boardings. Replace the placeholders and verify the definitions against the actual publisher documentation before use.

```json
{
  "version": "civic-indicators/v1",
  "mappings": [{
    "source_key": "regional-boardings-2024",
    "table_id": "<table_id>",
    "publisher": "<publisher>",
    "indicator": "boardings",
    "label": "Monthly passenger boardings",
    "territory_field": "region_code",
    "territory_level": "region",
    "period_field": "month",
    "value_field": "boardings",
    "method": "Validated entries including transfers",
    "universe": "Scheduled regional bus services",
    "quality": "Final published totals",
    "clock": "Europe/Madrid",
    "grain": "month",
    "start": "2024-01",
    "end_exclusive": "2025-01",
    "summary": "sum",
    "unit": "count",
    "missing_values": [".."]
  }]
}
```

Specify the exact raw `territory` code alongside each `source_key` in `compare_territories`. Two regions can come from the same table. To compare publishers, use separate source keys and a common indicator name. Check the [method matching rules](semantics.md#compare-measurements-across-publishers) and [territory key rules](territory-matching.md) before relying on aliases. When the two tables use different widths of Catalan municipal codes, pass the same verified boundary table IDs in both tools. The response includes the mapping file digest and pinned source references. The engine relies on operator review for the truth of those labels.

* The regular file must fit in 256 KiB with 1–128 mappings. Symlinks, duplicate keys, unknown fields and reused source/indicator pairs fail validation. Source keys and indicator IDs match `^[a-z0-9][a-z0-9._-]{0,95}$`. Each source key identifies one table and cannot shadow a pack release.
* Supply up to 20,000 periods in the half-open window. Use `YYYY-MM-DD` for `day`, `YYYY-MM` for `month` or `YYYY` for `year`. A selected territory can have at most one row per period. Duplicate or out-of-range periods fail. Null, blank and up to 16 optional exact `missing_values` are missing. Other values must be decimal numbers without exponents.
* Select a [supported unit and aggregation](units.md). The registry distinguishes counts, rates, denominators, pollutants and monetary scales. Supply an unweighted period mean or an additive sum only where appropriate. A conversion never authorizes summing non-additive series.
