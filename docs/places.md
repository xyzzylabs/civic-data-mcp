# Local place search and maps

`resolve_place` returns possible search centres or a district code. `get_geojson` maps a single installed spatial inventory. Both commands work offline and use the same JSON arguments over MCP. The default installation contains no downloaded municipal files.

## Search a Catalan municipality

Set `store` to a directory with [installed source packs](packs.md). Select the city explicitly to search named points from a pack. Unscoped searches keep using Barcelona municipal references. A name in one city cannot resolve against a different city's inventory.

```sh
printf '%s\n' '{"city":"Badalona","year":"2024","query":"Cultural"}' |
  civic -store "$store" resolve_place

printf '%s\n' '{"city":"girona","query":"Girona - Bombers"}' |
  civic -store "$store" resolve_place |
  jq -e 'select(.status=="resolved") | .candidates[0] |
         {snapshot_id,lat,lon,radius_m:500}' |
  civic -store "$store" get_geojson
```

- A city search includes installed point tables with a label and both WGS84 coordinate columns. A spelling such as `Mataró` matches the slug `mataro`. Labels are matched with case, punctuation and accent folding. A numeric suffix remains part of a point label. These tables do not supply a general address geocoder.
- `year` selects tables with that exact edition year. For schools, `2024` denotes the 2024/25 school year. The [school directory](https://analisi.transparenciacatalunya.cat/d/kvmv-ahh4) checked on 2026-12-23 contains two Badalona schools named Cultural, with distinct codes `08000864` and `08000918`. The first example returns `ambiguous` even with the year specified.
- If the best match comes from a table with multiple installed editions, the resolver fails with `ambiguous_edition`. Select the year or pass the exact `snapshot_ids` to use. Revisions within a year always require a snapshot choice. Multiple years of unrelated school records do not block a station lookup. Use `snapshot_ids` alone to infer the city from those references. All selected references must agree on city.
- The [XEMA station directory](https://analisi.transparenciacatalunya.cat/d/yqwd-vj5e) checked on 2026-12-23 includes historical locations. Girona - Bombers (`DM`) was listed as `Desmantellada`. A position on the map says nothing about whether a station was reporting at a given time. Use a measurement snapshot to establish coverage.

## Prepare Barcelona

Build `civic` from `./cmd/civic`. Select a private store and explicitly enable downloads for the reviewed source keys. Reuse an existing store if these captures are already installed.

```sh
store="$HOME/.cache/civic-data-mcp"
for key in streets addresses landmarks districts; do
  printf '{"source_key":"%s"}\n' "$key" | civic -store "$store" -online prepare_dataset
done
```

The [Barcelona pack](../internal/packs/barcelona.json) records the distribution URLs and byte digests. The following counts are observations from the pinned files used in local tests. The municipal catalogues were accessed on 2026-12-23.

| Reference | Contents | Limitations |
| --- | --- | --- |
| [Street register](https://datos.gob.es/es/catalogo/l01080193-callejero-de-la-ciudad-de-barcelona) | 4,770 municipal street codes and official names | 16 codes had no located address in the paired file. |
| [Building addresses](https://datos.gob.es/es/catalogo/l01080193-listado-de-direcciones-de-edificios-de-la-ciudad-de-barcelona) | 189,807 rows, including 189,805 points | 1,990 rows had no corresponding street code in the register. Located rows remain mappable. |
| [Points of interest](https://datos.gob.es/es/catalogo/l01080193-puntos-de-interes-turistico-dela-ciudad-de-barcelona) | 725 local points with names | The adapter projects ID, name, district and coordinates. Contact and free-text attribute fields stay out of query responses. |
| [Districts](https://opendata-ajuntament.barcelona.cat/data/dataset/808daafa-d9ce-48c0-925a-fa5afdb1ed41/resource/5f8974a7-7937-4b50-acbc-89204d570df9/download) | 10 boundary records | District names resolve to polygon identifiers. Historical boundaries are unverified. |

Use the access date as provenance only. A later directory can supply a fixed centre for a historical weather or mobility question, without establishing the location at that historical time.

## Resolve a place

```sh
printf '%s\n' '{"query":"Paseo de Gracia, 43"}' | civic -store "$store" resolve_place
printf '%s\n' '{"query":"Gràcia 43","limit":1}' | civic -store "$store" resolve_place
printf '%s\n' '{"query":"Sagrada Familia"}' | civic -store "$store" resolve_place
printf '%s\n' '{"query":"district Eixample"}' | civic -store "$store" resolve_place
```

- Use the point or district only for `status=resolved`. For `ambiguous`, request clarification. `total` counts the best matches before applying `limit` (default 5, maximum 20). Even one partial match needs clarification. `not_found` describes the supplied local data. Check `missing_references` for absent dataset IDs.
- The first example resolves to Passeig de Gràcia 43 in district `02` at 41.3916998, 2.1649596. The shorter query matches two street codes, including Travessera de Gràcia. The deployed language vocabulary folds accents, punctuation and case, recognizes common Catalan and Spanish road prefixes and includes selected English and Russian aliases. It does not translate arbitrary names.
- Building search joins `codi_via` to `codi_carrer`. It checks a published start or end number, including any letter. No interpolation or nearest-number fallback. A street without a house number returns an approximate mean of the corresponding address points. It can fall off the road. An exact named place takes priority over that approximate centre for the same name.
- `snapshot_id` identifies the source of the location. `street_snapshot_id` also identifies the official street register where applicable. Address IDs combine a street code with a one-based data row. District candidates carry a two-digit code and omit the point.
- By default the resolver looks for one installed municipal edition per reference. When multiple editions exist, pass `snapshot_ids` to restrict the search, including both street and address snapshots for a street lookup. Up to eight snapshots are allowed. Add `city` or pin the table explicitly to include named pack points. Synthetic and publisher snapshots cannot be combined.

## Export a GeoJSON page

This example uses `jq` to pass a snapshot ID into an offline map call after preparation.

```sh
id=$(printf '%s\n' '{"source_key":"landmarks"}' |
  civic -store "$store" -online prepare_dataset | jq -er .snapshot_id)
jq -n --arg id "$id" '{snapshot_id:$id,lat:41.39,lon:2.17,radius_m:1000,limit:10}' |
  civic -store "$store" get_geojson
```

Every collection reports the snapshot’s city and any declared `edition_year`. For profiles with a single declared key column, the original code is the candidate `id` and feature `properties.key`. For a city outside Barcelona, `resolve_place` also accepts an exact single-column key. Keep leading zeroes. Other profiles use the one-based row number for display only. Map feature IDs always include the snapshot and row number. Radius filters on profile points accept a WGS84 centre outside Barcelona. The snapshot fixes the city, so map queries need no separate city argument.

District filtering is Barcelona-only. For a district filter use `district` and `district_snapshot_id` in place of the circle. When mapping the district file itself, `district` alone suffices. Points inside or on the boundary are included. Whole road sections crossing the selection and whole intersecting district polygons are returned. The circle uses the [same local distance approximation as joins](joins.md). The radius range is 1–10,000 metres.

For the Bicing information snapshot and noise equipment register, include a second-resolution RFC3339 `at` inside the snapshot month. Static layers reject `at`. For example, set `info` to the installed April 2025 Bicing information snapshot ID.

```sh
jq -n --arg id "$info" '{snapshot_id:$id,at:"2025-04-15T12:00:00+02:00",limit:5}' |
  civic -store "$store" get_geojson
```

Bicing uses the most recent metadata tick up to 900 seconds old with no intervening missed station tick. `observed_at` identifies that tick. Noise installations use inclusive local calendar dates. `boundary_date=true` flags an installation or removal day with unknown hour. These points describe location metadata only. For measurements use `query_spatial` or `join_sources`.

Other supported inventories include weather stations, traffic gauges, cultural listings, agenda and auditorium rows, building addresses, points of interest, road lines, districts and custom tables with WGS84 mappings. Listing rows can repeat by attribute or indicator. Treat source labels as untrusted text.

`get_geojson` returns a FeatureCollection with coordinates in longitude, latitude order. `total` counts inventory rows or timeline IDs, `unlocated` counts unusable or unavailable positions and `matched` counts locations in the selection across all pages. The default page contains up to 20 features. The maximum is 100 with a 512 KiB budget for serialized features. For another page pass `next_cursor` as `cursor` with the same arguments. Each feature retains its source snapshot ID. Pagination follows input order or sorted timeline IDs.

## Replay tests

```sh
go test ./internal/adapters/barcelona/places
CIVIC_CATALONIA_STORE="$store" go test -count=1 -v -run TestCataloniaPlaceReferences ./internal/adapters/barcelona/places
CIVIC_PLACE_FILES=/path/to/municipal-files CIVIC_PLACE_STORE="$store" \
  go test -count=1 -v ./internal/adapters/barcelona/places
```

`CIVIC_CATALONIA_STORE` enables checks against the reviewed Badalona school editions and Girona station directory. `CIVIC_PLACE_FILES` points to the three municipal CSV files and their `pins.json` import manifest. `CIVIC_PLACE_STORE` enables read-only integration tests on an existing store with districts, road sections, Bicing information and noise equipment. Each variable enables its respective test independently.
