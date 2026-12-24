# Idescat tables, territorial selection and joins

The [Idescat Tables v2 API](https://www.idescat.cat/dev/api/taules/?lang=en) publishes a hierarchy of statistics, nodes, tables and territorial divisions. Each filtered JSON-stat response is a multidimensional table (a cube). The publisher caps a request at 20,000 cells. Filters reduce that size. The CLI page limit only changes the preview. See also the [use conditions](https://www.idescat.cat/dev/api/?lang=en). Both pages were consulted on 2026-12-23.

## Select a division

Both `query_portal` and `capture_portal` accept three-part table IDs. The engine reads the publisher's child list, validates the requested path and checks the geography and applied filters in the returned cube.

| Input | Selection |
|---|---|
| `"filters":{"MUN":"431482"}` | Require Tarragona. Reject an absent division or an ignored code. |
| `"preferred_municipality":"080193"` | Prefer Barcelona. When no municipality division is published, try county, territorial area, province, then Catalonia. |
| No geographic constraint | Prefer Catalonia, then province, territorial area, county or municipality. |
| Explicit fourth component, e.g. `naix/364/389/mun` | Use the specified leaf directly, including multi-municipality queries. |

An explicit territorial filter and a preference are mutually exclusive. If a municipal division exists but does not publish the requested code, the engine never substitutes another city. Inspect `idescat_selection.division`, `code`, `broader` and `available_divisions`. A fallback returns the selected division's rows. It does not infer a county or zone for the preferred city. Use `describe_portal_dataset` with a leaf and `resource_id:"MUN"` for the actual codes. Preserve leading zeros.

```sh
# Optional public request. Use a private store.
echo '{"portal":"idescat","dataset_id":"naix/364/389","filters":{"MUN":"431482","SEX":"TOTAL"}}' |
  bin/civic -online -store .local/my-tables capture_portal
```

## Inspect a local collection

The examples use the private audit store. For MCP, launch `bin/civic-data-mcp -store "$store"` and pass the same JSON objects. The following commands run offline.

```sh
set -eo pipefail
store=.local/idescat-coverage/store
echo '{"division":"mun","query":"afi/8604/8704"}' | bin/civic -store "$store" search_idescat
find_idescat_capture() {
  jq -nc --arg q "$1" '{query:$q}' | bin/civic -store "$store" search_idescat |
    jq -er 'select(.total==1) | .hits[0].capture_id'
}
left=$(find_idescat_capture afi/8604/8704)
right=$(find_idescat_capture xp/9122/10002)
jq -nc --arg id "$left" '{capture_id:$id,offset:20,limit:3}' |
  bin/civic -store "$store" read_idescat
jq -nc --arg id "$left" '{capture_ids:[$id],full_cube:true}' |
  bin/civic -store "$store" profile_portal | jq '{scope,time,municipality}'
jq -nc --arg l "$left" --arg r "$right" '{left_capture_id:$l,right_capture_id:$r}' |
  bin/civic -store "$store" plan_idescat_join |
  jq -ec '.combined.join' |
  bin/civic -store "$store" join_portals | jq '{total_pairs,matched_buckets}'
```

- `search_idescat` searches titles and paths in a dedicated local store of up to 512 entries and 64 MiB of captures. Each hit represents one verified capture. Check filters and geography if multiple captures share a table.
- `replay_portal` reproduces the saved preview. `read_idescat` pages through the filtered response, with up to 20 cells per call. `full_cube:true` with a single capture ID uses that same complete response for profiling and joins. All three paths verify the saved page and the underlying responses. Projection is preserved. A filtered cube can be complete even when it covers a single city.
- `plan_idescat_join` compares distinct tables with one supported time dimension. Keep the time dimension, geographic dimension and `value` when projecting. The result always includes an annual comparison. It adds geographic and combined comparisons for the same supported level. Pass the corresponding `join` object to `join_portals` and compare its `result_sha256` with the plan. Check the year count for gaps.
- For finer comparisons, set `grain` in the returned join to `semester`, `quarter` or `month` where the data allow. Calendar buckets use `2025-S1`, `2025-Q1` and `2025-01`. Optional `start` is inclusive and `end` exclusive. A coarse source cannot be split into finer observations.
- A `MUN` key uses municipality codes. `AT_key` combines a single published classification version and territorial area code. An area total cannot match a zone. `CAT` is one Catalonia-wide geography. A common year alone can span different spatial levels. Treat changes in geographic definitions as a separate review question.
- Null measurements are excluded as `missing_value`. Numeric zero is valid. Status flags and units remain available. A projection omitting `value` supports generic key matching only. Read totals and components separately. A count of cell pairs includes combinations of category values and is unsuitable for estimating people or events.

## Match coordinates from another portal

Supply `same_municipality:true` with the ordered municipal boundary tables. A published code must resolve in that index. A point or whole polygon on the other side must have one containing municipality. Omit the radius and `territory_code` in this mode. This example assumes the same store contains the two verified municipal partitions and the historical housing sample.

```sh
h=.local/idescat-coverage
jq -ec '{territory_table_ids,same_municipality:true,grain:"year",
  left:{full_cube:true,capture_ids:[.tables[]|select(.dataset_id=="naix/364/389")|.capture_id]},
  right:{sample_id:(.partners[]|select(.dataset_id=="txkt-yjtq")|.history_id)}}' "$h/report.json" |
  bin/civic -store "$h/store" join_portals | jq '{total_pairs,matched_buckets,matches}'
```

The result relates rows at municipality level. It does not locate a person, household or statistical event at the partner's coordinates. The supplied boundaries have a fixed vintage.

## Build and replay a batch

Use one distinct three-part table ID per line, up to 256. The default command prints the planned requests. Use `-online` explicitly to capture them, once per table. Reuse the journal and store for repeat analyses. A refresh may produce a different edition.

```sh
go build -o bin/ ./cmd/...
h=.local/idescat-coverage
bin/civic-idescat -store "$h/store" -cohort "$h/cohort.txt" -prefer-municipality 080193

# Optional network acquisition in a separate directory.
work=$(mktemp -d .local/idescat.XXXXXXXX)
bin/civic-idescat -store "$work/store" -cohort "$h/cohort.txt" \
  -prefer-municipality 080193 -online > "$work/journal.json"
bin/civic-idescat -store "$work/store" -cohort "$h/cohort.txt" \
  -analyze "$work/journal.json" > "$work/report.json"
```

For the optional cross-portal matrix, use `-boundaries` with an ordered JSON array of municipality table IDs and `-partners` with an array of objects containing `dataset_id` and `history_id`. Import the corresponding tables and histories into the same store first. The original catalogue scan is immutable. Include the new store's `portal-pages` directory with `-portal-audit` in [the reconciled inventory](historical-coverage.md#count-distinct-local-sources).
