# Inspect saved samples

Use `inspect_sample` to check what a saved portal capture can answer before choosing a comparison or join. The tool verifies the catalog, reconstructs the original page and profiles a local slice. It returns field names, observed types, missing counts, recognized axes, aggregate diagnostics and publisher receipts. It works offline and leaves the store unchanged.

Start with a sampled entry in [the semantic catalog](semantics.md). Pass exactly one identifier, either its `source_id` or its `capture_id`. Source IDs are specific to one catalog. The tool resolves the matching capture in that catalog, returns `resolved_capture_id` and verifies the stored bytes. Supply `catalog_id` when the store contains multiple portal catalogs. The CLI and MCP tool take the same arguments.

```sh
jq -n --arg id "$capture_id" '{capture_id:$id, limit:100}' |
  bin/civic -store "$store" inspect_sample |
  jq '{scope, captured_page_rows, available_rows, rows, next_offset,
       group_options, geometry_types, measures, sources}'
```

`offset` starts at zero within the local scope. Follow `next_offset` with the same capture. The default limit is 100 rows or cells, with a maximum of 1,000 per call. `captured_page_more` describes the original preview. The final local slice need not be the end of the source.

| Scope | Accessible observations |
| --- | --- |
| `saved_file_query` | CSV, JSON and GeoJSON files. The original parser reapplies the saved projection and filters to verified file bytes. |
| `saved_cube_query` | Idescat JSON-stat cells in the stored query, up to 20,000 cells. Check `idescat_selection` for the actual territorial division. |
| `saved_page` | ArcGIS and other paginated APIs. Only the captured page is available. The layer total can remain unknown. |

## Check time intervals

When an automatic time field resolves on every row, `observed_spacing` reports distinct periods, repeated period rows and the shortest and longest observed gaps. Explicit offsets allow elapsed time in UTC, including sub-hour differences before any hourly grouping. Calendar labels use days or months. A floating clock cannot establish elapsed time. Gaps describe the union of times in the slice. Multiple stations can share a timestamp or fill gaps in each other's series. Check each observation key separately before inferring cadence or missing data.

## Check a grouping

Set `group_by` to `auto` for an initial view. This checks only safe grouping options and selects the first one that splits the slice into 2–100 groups. It considers `CONCEPT`, time, municipality, geometry type and then other published cube categories in alphabetical order. Read `resolved_group_by` to see which key was used. When no eligible split exists, the tool returns a slice summary without groups. Automatic choices may change across pages.

For a consistent grouping across slices, use a key from `group_options` on each slice. Choices can include `time`, `municipality`, `geometry` and published Idescat dimension codes. Up to 100 groups are allowed. A page can end in the middle of a group. Keep the scope and original labels when interpreting counts.

For example, the [Idescat monthly affiliation table](https://api.idescat.cat/taules/v2/afi/8604/8704/mun/data?MUN=080193) has a municipal query for Barcelona. For a saved capture with `MONTH` in `group_options`, inspect how many cells each month contains.

```sh
jq -n --arg id "$capture_id" '{capture_id:$id, group_by:"MONTH", limit:1000}' |
  bin/civic -store "$store" inspect_sample |
  jq '{territory:.idescat_selection, groups, next_offset}'
```

A [Barcelona bicycle anchorage file](https://opendata-ajuntament.barcelona.cat/data/dataset/6778b87d-da09-4eb8-9504-5c9ae5fbfad9/resource/10dd9f56-e573-4e89-aa49-b0a18fb54c48/download) can instead be grouped by `geometry`. Geometry type counts describe feature declarations. Check the selected spatial axis and valid rows before joining. Both publisher inputs were accessed on 2026-12-23.

## Interpretation

- Numeric counts cover recognized measurements and unprojected Idescat value cells. Flagged cells are excluded first. Missing observations remain missing. Text with an ambiguous decimal or grouping separator counts as invalid for this check.
- Only typed cube values can have a minimum and maximum. The eligible cells must share one concept code and identical, nonempty unit metadata. That metadata may specify display precision alone. Verify the unit with the publisher. A range across categories can include subtotals.
- Group labels are limited to accepted time and municipality formats, geometry types and statistical category codes. Free-text labels and arbitrary row projections are unavailable.
- These checks establish local coverage. [Automatic acquisition and selection](acquire-source.md) separately require a reviewed projection, scope and publisher evidence.
