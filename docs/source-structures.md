# Find sample structures

Use `semantic_catalog` with `structure` or `sample_grain` to locate time series, statistical cubes, territorial keys and geometry in a [saved portal catalog](portal-catalog.md). Both options work offline in the CLI and MCP. They use the saved catalog profiles. A subsequent [sample inspection](inspect-sample.md) needs the original capture.

## Screen the catalog

Set `store` to the collection holding the catalog. If there are multiple indexes, include `catalog_id`. Add `directory_ids` to choose up to 24 publisher directories. Otherwise the tool uses the sole catalog and the available directories, as in [source discovery](find-source.md).

```sh
civic=bin/0.57.0-rc.1/civic
echo '{"structure":"all","limit":1}' |
  "$civic" -store "$store" semantic_catalog |
  jq '{sources:.total, structure_inventory}'

echo '{"structure":"space_time","sample_grain":"day","limit":5}' |
  "$civic" -store "$store" semantic_catalog |
  jq '{total,next_offset,rows:[.rows[] | {title,url,capture_id,
       space:.structure.space.selected, time:.structure.time.selected,
       joint_rows:.structure.space_time_rows}]}'
```

The inventory covers the entire pinned catalog before filtering. The `total` field counts entries matching all filters. Use `next_offset` as the next request's `offset`. Features overlap, so their counts cannot be added to obtain a unique dataset count. A source may represent only a few observed rows.

| `structure` | What qualifies |
| --- | --- |
| `all`, `unprofiled` | All entries, or just those lacking a nonempty sampled capture profile. Check `availability` for context. |
| `temporal`, `timestamp` | At least one temporal candidate with usable or unresolved sample values. The timestamp subset has hour precision. A candidate may represent publication or update time. |
| `time_series` | An automatically selected time axis and a potential value column. Check distinct periods, units, suppression and observation keys before aggregation. |
| `multidimensional` | A potential value plus at least two inferred dimensions. A selected period counts as one dimension. A district code and its name count as one. |
| `geographic`, `geometry` | Territorial or geometry fields, or geometry fields only. Some coordinates require an explicit axis choice and coordinate reference system. |
| `polygon` | A polygon candidate with parsed or unresolved sample rows. Confirm the CRS and boundary vintage. |
| `space_time`, `municipality_time` | The automatic time axis and the indicated spatial axis are usable together on at least one sampled row. |
| `spatiotemporal` | Union of the two preceding filters. |
| `jsonstat`, `arcgis`, `csv` | Saved JSON-stat cells, ArcGIS GeoJSON or DIBA ArcGIS, and CSV including SEPE respectively. |

`sample_grain` accepts `hour`, `day`, `month`, `quarter`, `semester` or `year`. It selects only automatically resolved periods and can be used alone. The observed precision does not establish a regular reporting frequency. A survey's hour-of-day category can coexist with a yearly time axis. Inspect `structure.time.candidates` for unresolved offsets, conflicting fields and publication clocks.

## Inspect the matching page

For a store with Idescat captures, pass the matching `source_id` to `inspect_sample` for automatic grouping. Use the returned `group_options` for any subsequent explicit grouping. A saved catalog may reference a capture held in a different store.

```sh
request=$(echo '{"structure":"jsonstat","portal":"idescat","limit":1}' |
  "$civic" -store "$store" semantic_catalog |
  jq -ce 'select(.total > 0) | {catalog_id:.scope.catalog_id,
         source_id:.rows[0].source_id,group_by:"auto",limit:100}') &&
  echo "$request" | "$civic" -store "$store" inspect_sample |
  jq '{portal,dataset_id,rows,resolved_group_by,group_options,measures}'
```

Use [portal profiles and joins](portal-joins.md) to review clock, geometry and observed coverage. The structure screen does not download records or authorize automated comparisons. Combine it with `acquisition:"eligible"` to apply the independent [acquisition checks](acquire-source.md). The `value_candidates` list can include text or generic amounts whose units remain unknown.
