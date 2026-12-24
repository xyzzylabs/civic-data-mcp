# Read an imported source

Use [search](search.md) to find editions. Every imported snapshot supports
`describe_dataset` and receipt replay. Check the returned `tools` before
choosing an operation. `table` lists the available fields, row count and
empty-cell counts in the same column order.

## Operator import

Keep original captures, manifests and the private store outside the checkout.
The [edition registry](../internal/tabular/editions.go) lists exact public URLs,
basenames and schemas for the native tables captured on 2026-12-18.
The operator supplies a separately trusted [pin](barcelona.md) per file
with `file`, `url` and `sha256` in `inputs`, plus the manifest's `access_date`.
A supplied `catalogue` must also match. No URL is fetched.

```sh
# Set store, pins and captures to your private paths.
bin/civic -store "$store" import -manifest "$pins" -month 2024-04 \
  -archive "$captures/2024_04_Abril_TRAMS_TRAMS.csv"
bin/civic -store "$store" import -manifest "$pins" \
  -archive "$captures/2024_consum_electricitat_bcn.csv"
```

Use `-month` for traffic states, itinerary times, monthly municipal air files,
`air.json`, `culture_locations.json` and [monthly profiles](spatial.md).
Omit it for annual files, other listings, boundaries, dictionaries and metadata.
The month selects an edition. A table retains its native time labels and has
no inferred time zone. Published UTC fixture timestamps keep their UTC meaning.

## Inspect, filter and count

```sh
edition=$(echo '{"query":"road traffic","language":"en","month":"2024-04"}' |
  bin/civic -store "$store" search_datasets |
  jq -ce '[.matches[].editions[] | select(.parser=="native-traffic/v1")] |
    if length==1 then .[0] | {snapshot_id} else error("select one edition") end')
echo "$edition" | bin/civic -store "$store" describe_dataset

echo "$edition" | jq '.+{filter_column:"data",equals:"20240401",prefix:true,
  columns:["idTram","data","estatActual"],limit:3}' |
  bin/civic -store "$store" query_data

page=$(echo "$edition" | jq '.+{group_by:"estatActual"}' |
  bin/civic -store "$store" query_data)
echo "$page" | jq '{total_rows,matched_rows,groups}'
echo "$page" | jq '{evidence_id}' | bin/civic -store "$store" get_evidence
```

The same arguments work over MCP stdio. Keep returned text untrusted, including
events and catalogue descriptions. A shared store can expose calendar, fixture
and event information. Use separate stores when an analysis requires isolation.

- Cells are strings. Codes, leading zeros and whitespace matter. Missing,
  null and empty cells appear as `""`. Use `filter_column` with `equals` for
  literal equality or add `prefix:true` with a nonempty value.
- Omit `columns` for all exposed fields, or request up to 12 in any order.
  Rows follow source order. `group_by` instead counts records by a single
  field and sorts keys bytewise. Empty fields form their own group.
- `total_rows` covers the source. `matched_rows` covers every match, including
  other pages. Pages default to 10 records, allow 1–20 and stop when the
  encoded row arrays would exceed 512 KiB. Send `next_cursor` as `cursor`
  with the same arguments until empty. Each page verifies and scans the file.
- A normalized request excluding its cursor can use up to 1,316 bytes.
  Grouping allows 50,000 keys of up to 512 bytes each. A native source is
  limited to 48 MiB, 2.5 million records and 384 KiB per cell.
- `get_evidence` verifies the source, index and exact result. The locator
  contains readable query parameters. Keep it with the private inputs.

## Interpretation

| Source | Available records and limits |
|---|---|
| Roads, routes and gauges | Keep predicted and current fields separate. Code `0` can indicate missing data. Gauge statistics aggregate day types. |
| Electricity, incidents and port traffic | Retain source time bands, categories and monthly aggregates. |
| Air quality | Municipal files expose hourly slots and validity flags. The regional export has grouped counts only. |
| Geography | District WKT, derived GeoJSON and bounds, plus a separate road reference. Historical validity is unverified. |
| Culture, sport and holidays | Published records, schedules and annual indicators. Municipal agendas omit contact and free-form attribute columns. Repeated listings may describe one event. The municipal iCalendar covers 2026–27 only. |
| League fixtures | Public season tables embedded in HTML. File extensions alone do not identify their format. |
| Weather | XEMA tables expose raw half-hours and flags. Use `get_weather_coverage` for validated hours. Dictionaries and station listings describe the source. |
| CKAN and Socrata | Each row is a distribution or a column definition. Metadata does not establish measurement availability. |

[Noise](barcelona.md), [Bicing](bicing.md) and [weather](spatial.md) retain
their specific analytical operations. Table support alone does not establish
hourly alignment, spatial eligibility or compatibility with `compare_periods`.

[Join compatible snapshots](joins.md) with `join_sources`. Check the
edition's `tools` list first. Catalogue-only responses remain available
through `query_data` and cannot serve as observation layers.

## Verify the installed collection

The 2026-12-18 collection contained 54 distinct bodies for 33 datasets and
feeds. Different equipment months and road catalogue references produced
56 imports. [Dispensari](port-weather.md) is a separate source. To compare CLI
and MCP discovery, field descriptions, table responses and receipts, put the
import responses into one JSON array and run the integration test locally.

```sh
# Keep the array outside the directory with the individual import responses.
jq -s . "$imports"/*.json > "$work/inventory.json"
CIVIC_INVENTORY="$work/inventory.json" CIVIC_STORE="$store" \
  go test -count=1 -run '^TestNativeReferenceStdio$' ./integration
```
