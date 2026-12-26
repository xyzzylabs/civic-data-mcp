# Municipal building footprints

Use `capture_cadastre` to inspect one Spanish Catastro INSPIRE Buildings release. Use `read_cadastre` to query the verified local copy by projected bounds. The two tools accept the same JSON over the CLI and MCP. A local ZIP import is available only through the CLI.

## Select a municipality

The [Dirección General del Catastro INSPIRE portal](https://www.catastro.hacienda.gob.es/webinspire/) links to the [Buildings Atom catalog](https://www.catastro.hacienda.gob.es/INSPIRE/buildings/ES.SDGC.BU.atom.xml). Service reference checked 2026-12-26. Use the exact municipality directory token for a release with a supported layout. Barcelona also accepts `Barcelona` or `08900`. Its cadastral code differs from municipality INE code `08019`. Other cities require their publisher token. There is no automatic conversion from a town name or INE code.

```sh
civic=bin/0.57.0-rc.1/civic
store="$PWD/.local/geography"
echo '{"municipality":"Barcelona","dry_run":true}' |
  "$civic" -store "$store" -online capture_cadastre
```

A preview constructs the source URL without reading the network or saving anything. The zero counters in a preview have no coverage meaning. To acquire the municipality, remove `dry_run`. This can fetch a complete ZIP even when the eventual query covers only one block. The client permits only the publisher's HTTPS Buildings path. It rejects redirects and never follows addresses or media links in the XML.

```sh
id=$(echo '{"municipality":"08900-BARCELONA"}' |
  "$civic" -store "$store" -online capture_cadastre | jq -er .capture_id)
```

A single matching local capture is reused after verification. An optional `sha256` selects a specific ZIP and rejects mismatched bytes. Multiple matching captures require an explicit capture ID for offline reading. Set `refresh` to request the current release again. A receipt with `origin: local_import` identifies operator-supplied bytes even when selected through the online tool. Use `origin: publisher` to distinguish a direct capture.

### Import a saved edition

The [Barcelona ZIP](https://www.catastro.hacienda.gob.es/INSPIRE/Buildings/08/08900-BARCELONA/A.ES.SDGC.BU.08900.zip) captured on 2026-12-25 has a metadata date of 2026-08-21 and contains 49,665,502 bytes. A later request at the same URL can return a different edition. A fresh HTTPS availability check on 2026-12-26 failed certificate verification on the test workstation. The recovered edition below was verified against its independent pin. Fresh online retrieval remains unverified there.

```sh
id=$(echo '{"municipality":"Barcelona","access_date":"2026-12-25","sha256":"d0109c0cb7e95b80ec29f8a8ca27e9fb999dde8fcddd41d6346a5bd66984fac8"}' |
  "$civic" -store "$store" import_cadastre -archive "$zip" | jq -er .capture_id)
```

Set `zip` to the path of that saved ZIP. Preserve the actual access date of your input when importing a different edition.

## Query a projected rectangle

```sh
jq -n --arg id "$id" '{
  capture_id:$id, crs:"EPSG:25831",
  bbox:[429460,4581004,431760,4583694],
  kind:"BuildingPart", positive_floors:true, limit:2
}' | "$civic" -store "$store" read_cadastre |
  jq '{total,matching_features,matching_interior_rings,next_offset,rows}'
```

- A bbox contains minimum easting, minimum northing, maximum easting and maximum northing in metres. Use the native `crs` reported by the capture. There is no reprojection. Omit both fields for the entire municipality.
- Default `spatial_filter` is `intersects`. Boundary contact counts. A box wholly inside a courtyard does not match. Returned rings retain their full coordinates outside the box. `first_vertex` instead selects an exterior ring whose first coordinate falls within the inclusive box. This sampling rule can reproduce earlier crops but misses some intersecting footprints.
- `kind` accepts `Building` or `BuildingPart`. Omitting it returns both, so counting all rows as buildings would double count. `total` counts matching polygon patches. `matching_features` counts distinct source features. `matching_interior_rings` counts holes in those patches. `capture` always summarizes the entire municipality.
- Each `rows` entry identifies the original feature and one-based patch. `rings[0]` is the closed exterior. Later rings are holes. The coordinates retain the publisher's projected units. The API checks finite coordinates, pair counts and closure. It does not repair invalid topology.
- `floors_above_ground` preserves zero and returns JSON null for an unavailable count. `positive_floors` excludes both. Storey counts do not measure roof elevation or building height.
- `construction` preserves the source's beginning and end. `single` requires equal valid date-times. `interval` requires ordered distinct endpoints. Missing or invalid values stay `unknown` or `invalid_or_incomplete`. The date describes a surviving record. It cannot establish the complete building stock of an earlier year. `parent_construction` is reported separately for parts matched by removing the publisher's `_partN` suffix. An absent parent is counted and never imputed.

## Verification and limits

The saved Barcelona edition yielded 69,911 buildings, 319,559 parts, 401,110 polygon patches and 49,391 holes. Of the parts, 43,053 recorded zero floors. All parts had a parent. The citywide single-date histogram contained 62,281 buildings dated 1800–2026 inclusive, of which 51,562 were dated before 1980. There were 7,159 valid intervals and 341 unknown or invalid construction dates. Ten of those 341 had unpadded years of one to three digits. Strict parsing preserves them as invalid, including three records with unequal endpoints.

For the rectangle above, 41,319 positive-storey parts intersected the box, with 4,346 holes. With `"spatial_filter":"first_vertex"` the counts were 40,960 and 4,261. These figures apply only to that edition and selection.

The importer accepts the municipal GML Surface / PolygonPatch layout in EPSG:25829, EPSG:25830, EPSG:25831 or EPSG:4083. It reads Building and BuildingPart and ignores OtherConstruction. The ZIP limit is 64 MiB with at most 1.5 GiB expanded overall, 1 GiB per entry, one million features and a 512 MiB derived index. The store holds `source.zip`, `receipt.json` and `patches.ndjson` under `cadastre/<capture_id>/`. Keep this directory private. The capture ID binds the receipt, source and index digests.

Each page verifies the receipt and hashes both files, scanning the index in source order. Use `offset` with `next_offset` and `limit` from 1 to 20, default 5. Responses over 512 KiB fail. For downstream local bulk work verify `index_sha256` against the saved NDJSON file before reading it directly. The MCP interface does not accept paths.
