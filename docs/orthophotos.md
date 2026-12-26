# ICGC historical orthophotos

Use `search_orthophotos` to discover dated imagery for an area. Select a published epoch, save one JPEG with `capture_orthophoto` and compare two to six saved frames with `compare_orthophotos`. The full CLI and MCP server accept the same JSON requests. Only discovery and acquisition need `-online`. A saved JPEG is a rendering of an ICGC map layer. The renderer does not supply an original aerial negative.

## Check the Barcelona waterfront

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/geography"
box='[430596,4580829,434404,4582971]'
jq -cn --argjson box "$box" '{bbox:$box,crs:"EPSG:25831",years:[1983,1990,1993,2025]}' |
  "$civic" -store "$store" -online search_orthophotos |
  jq '{total,rows:[.rows[]|{epoch,layer,mosaic,coverage}]}'
```

The [ICGC service description](https://www.icgc.cat/ca/Geoinformacio-i-mapes/Geoinformacio-en-linia-Geoserveis/WMS-Ortoimatges/WMS-Ortofoto-Territorial) explains how several flight years can make up one mosaic. For this area `1983-1989` is a period. Selecting 1983 can return the whole mosaic. The more recent `1990`, `1993` and `2025` groups have single-year labels. Even a single-year label does not give a flight day. This adapter does not infer a date for each pixel.

- `bbox` is [minimum x, minimum y, maximum x, maximum y]. Use EPSG:25831 metres by default, up to 64 km per side. In EPSG:4326 use longitude, latitude, longitude, latitude up to 0.6 degrees per side. The adapter handles the WMS 1.3.0 axis swap for EPSG:4326.
- Omit `years` to browse all periods. Supply up to 12 distinct years to match any overlapping period. Set `include_details` to true to include individual year and resolution layers. The list excludes provisional, undated, infrared and dynamic time layers.
- `total` counts matching layer names in [GetCapabilities](https://geoserveis.icgc.cat/servei/catalunya/orto-territorial/wms?REQUEST=GetCapabilities&VERSION=1.3.0&SERVICE=WMS). Results are chronological. Use `limit` (1–6) and `offset` with `next_offset`.
- Each returned eligible layer receives one transparent 128 × 128 PNG probe. `coverage.data_pixels` counts pixels with nonzero alpha. `full`, `partial` and `empty` describe that sample. `uniform` means no variation in the rendered pixels. `restricted` means no probe was requested. A valid layer name alone never establishes coverage. Blank previews can miss narrow features. A rendered pixel does not establish accuracy or land use.

On 2026-12-26 the service returned 16,384 rendered pixels for the [1983–1989 coastal probe](https://geoserveis.icgc.cat/servei/catalunya/orto-territorial/wms?REQUEST=GetMap&VERSION=1.3.0&SERVICE=WMS&CRS=EPSG:25831&BBOX=430596,4580829,434404,4582971&WIDTH=128&HEIGHT=128&LAYERS=ortofoto_blanc_i_negre_1983-1989&STYLES=&FORMAT=image/png&TRANSPARENT=TRUE) and zero for the [2025 open water control](https://geoserveis.icgc.cat/servei/catalunya/orto-territorial/wms?REQUEST=GetMap&VERSION=1.3.0&SERVICE=WMS&CRS=EPSG:25831&BBOX=476000,4521000,477000,4522000&WIDTH=128&HEIGHT=128&LAYERS=ortofoto_color_2025&STYLES=&FORMAT=image/png&TRANSPARENT=TRUE).

## Verify and compare aligned frames

Use the exact `epoch` from a search result. For a resolution-specific result include its `layer`. Start with `dry_run:true` to inspect the generated address without contacting ICGC or writing files. Preserve the aspect ratio of your bounds. The following requests use the same coastal frame.

```sh
capture_waterfront() {
  jq -cn --argjson box "$box" --arg epoch "$1" \
    '{bbox:$box,crs:"EPSG:25831",epoch:$epoch,width:2048,height:1152}' |
    "$civic" -store "$store" -online capture_orthophoto
}
first=$(capture_waterfront 1983-1989 | jq -er .capture_id)
second=$(capture_waterfront 1993 | jq -er .capture_id)
jq -cn --arg a "$first" --arg b "$second" '{capture_ids:[$a,$b]}' |
  "$civic" -store "$store" compare_orthophotos |
  jq '{rows:[.rows[]|{epoch,attribution,license,url,sha256,path}],differences}'
```

`path` is relative to the selected store. JPEG has no alpha mask. The capture check rejects uniform or blank imagery and reports `signal` with the count of pixels having luma from 5 through 250. Shadows, water and bright roofs can affect this heuristic. Use PNG probes for coverage screening.

An offline comparison rechecks the digest, request and dimensions of each saved image. Distinct epochs must have identical bounds, CRS, width and height. For consecutive frames ordered by period start and end, the reader samples the centres of a 32 × 32 grid. `common_samples` counts positions within the luma range on both frames. `mean_absolute_luma_difference` is omitted when no positions qualify. Lighting, colour versus monochrome, season, resolution and alignment can all affect this statistic. It cannot measure construction, identify a demolition or prove a change of use.

## Reuse a previously saved JPEG

The full CLI can import a regular JPEG offline without transmitting it. Supply the same capture arguments plus `source_url`, `sha256` and `access_date` from an independently recorded source manifest. Use the UTC access day in YYYY-MM-DD format. The URL must match the generated GetMap request exactly. File paths and import are unavailable over MCP.

```sh
"$civic" -store "$store" import_orthophoto -archive "$jpeg" < "$manifest"
```

The receipt distinguishes `local_import` (operator provenance) from `icgc_wms` (publisher retrieval). Import verifies the supplied pin and image dimensions. It cannot independently establish that an operator obtained the image from the declared source. A matching request reuses the saved receipt unless `refresh:true` is set. Refresh preserves earlier captures by ID. The capabilities document and area probes are cached by UTC day. Each acquisition accepts dimensions from 32 to 4,096 pixels per side, up to 20 MiB per JPEG. The reader caps XML at 1 MiB and each probe at 256 KiB. It refuses redirects and caller-provided endpoints.

## Attribution and scope

ICGC lists [reuse terms and attribution guidance](https://www.icgc.cat/ca/LICGC/Informacio-publica/Transparencia/Reutilitzacio-de-la-informacio) for its own geoinformation under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/), with exceptions including American flights. This adapter limits acquisition to reviewed visible-spectrum periods in 1970–2025. Keep the ICGC credit, layer, original request, source and license links. Identify modifications and check product-specific restrictions before external use. All linked ICGC materials on this page were checked on 2026-12-26.
