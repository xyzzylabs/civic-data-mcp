# MITMS district flows

**Development sample only.** `read_mobility_flows` pages through directed pairs of ministry districts by published departure hour for one municipality and one date. Barcelona's April sample is deliberately incomplete. It tests ingestion, geography, weights and missingness. No cell from that sample is safe to use as an hourly total.

[Basado en datos abiertos MITMA](https://movilidad-opendata.mitma.es/). All ministry links and artefacts below were checked on 2026-12-24.

## Which April files exist?

The ministry's basic study publishes daily national gzip files. These are the non-truncated public object listings for April 2024. The totals are compressed bytes listed, **not** bytes downloaded.

| Release | Days listed | Missing dates in April | Listed bytes | 1 April bytes |
|---|---:|---|---:|---:|
| [District trips](https://movilidad-opendata.mitma.es/?prefix=estudios_basicos/por-distritos/viajes/ficheros-diarios/2024-04/) | 29 | 18 | 6,092,055,621 | 188,391,631 |
| [Municipality trips](https://movilidad-opendata.mitma.es/?prefix=estudios_basicos/por-municipios/viajes/ficheros-diarios/2024-04/) | 29 | 18 | 4,402,169,207 | 142,365,690 |
| [Large urban area trips](https://movilidad-opendata.mitma.es/?prefix=estudios_basicos/por-GAU/viajes/ficheros-diarios/2024-04/) | 29 | 18 | 2,834,911,419 | 96,551,508 |
| [Daily discarded districts](https://movilidad-opendata.mitma.es/?prefix=estudios_basicos/calidad/ficheros-diarios/2024-04/) | 27 | 4, 18, 19 | 2,361 | 64 |

A district HEAD returned 404 for 18 April. The 4 and 19 April district objects returned 200, and decoding their first 4,096 compressed bytes confirmed the requested dates. The daily quality sidecars for those two dates were absent. This reader requires the sidecar. There are 27 candidate file pairs by filename alone. Only 1 April was checked for Barcelona observations. No monthly coverage or representativeness follows from these counts.

## What the cells mean

The [ministry methodology, v3 dated 2024-02-01](https://cdn.transportes.gob.es/portal-web-transportes/ministerio/bigdata/a3_informe_metodologico_resumen_v3.pdf) (printed pp. 4–5 and 16–20) and [indicator workbook](https://movilidad-opendata.mitma.es/LEEME_Especificaciones_indicadores_OpenDataMovilidad.xlsx) (EB, Viajes distritos) describe the source. The date range here ends on 2025-06-30, before the later methodology change.

- The universe is trips over 500 m by residents of Spain with at least one endpoint in Spain. This reader selects only journeys **within** the chosen municipality, including origins equal to destinations. It omits all trips crossing its boundary. Each row is an aggregate stratum.
- `fecha` is the study date. `periodo` is a two-digit departure hour from 00 to 23. For foreign origins the ministry uses the hour of entry into Spain. The reader retains the domestic hour label. Timezone and daylight-saving treatment are unspecified in the checked definitions. No UTC conversion, arrival-time inference or automatic join to other clocks is supported.
- `viajes` is already expanded. `viajes_km` is expanded great-circle trip-kilometres, with the domestic portion counted for external trips. The engine sums the source decimals once as integer thousandths, including rows with `NA` age or sex. It never counts handsets, unique people, stops or visits. It emits no demographic strata.
- The methodology describes dropping strata below 1% sample coverage and withholding indicators for zones losing over 20% of the sampling frame. Other privacy rules can apply. The actual discarded-district sidecar is pipe-separated CSV. A flagged origin or destination produces `excluded_zone`. Contradictory records stop import.
- A present cell has status `partial` for a prefix or `reported` for a complete file. An empty cell has `absent_in_prefix` or `unreported`. There is no inferred zero. A numeric zero in captured source rows is preserved as `"0.000"`. Even a complete file cannot establish that an absent cell was suppressed for any particular reason.

## Geography and vintage

The methodology describes 3,909 base zones, including Spanish census district groupings and French and Portuguese NUTS 3 regions. The other products have 2,735 municipality-level and 2,203 large urban area zones. Use the actual crosswalk rather than truncating IDs.

The [zone listing](https://movilidad-opendata.mitma.es/?prefix=zonificacion/&max-keys=100) dates the checked geography files to 2023-04-19. The DBF header carries 2022-12-20. Neither date proves when the boundaries were legally effective. The [crosswalk](https://movilidad-opendata.mitma.es/zonificacion/relacion_ine_zonificacionMitma.csv) maps all 1,068 unique census sections of INE `08019` to ten districts `0801901` through `0801910`. These match the INE district identifiers and [ministry names](https://movilidad-opendata.mitma.es/zonificacion/zonificacion_distritos/nombres_distritos.csv), ministry municipality `08019` and `GAU Barcelona`. The GAU has a wider extent. No outside municipality maps into the ten selected districts.

The [DBF](https://movilidad-opendata.mitma.es/zonificacion/zonificacion_distritos/zonificacion_distritos.dbf) and [SHX](https://movilidad-opendata.mitma.es/zonificacion/zonificacion_distritos/zonificacion_distritos.shx) each index 3,909 shapes. Records 508–517 match the Barcelona IDs. A 34,464-byte range of the [polygon file](https://movilidad-opendata.mitma.es/zonificacion/zonificacion_distritos/zonificacion_distritos.shp) at bytes 3,228,568–3,263,031 returned exactly those ten polygon records. The [projection](https://movilidad-opendata.mitma.es/zonificacion/zonificacion_distritos/zonificacion_distritos.prj) is ETRS89 UTM zone 30N in metres. The reader uses only the crosswalk and names. There is no point, venue, 250 m grid, centroid or allocation of trip weights below the native district.

## Operator commands

Run from the checkout. Use a private `STORE`. [Reviewed input pins](../examples/flows/inputs.json) contain the official URLs, byte lengths, modification times, ETags, capture date and SHA-256 digests.

```sh
go build -trimpath -o bin/ ./cmd/civic-flows ./cmd/civic ./cmd/civic-data-mcp
STORE=$(mktemp -d)
bin/civic-flows -store "$STORE" -manifest examples/flows/inputs.json -fetch-prefix
bin/civic -store "$STORE" read_mobility_flows < examples/flows/april-2024.json
bin/civic -store "$STORE" read_mobility_flows < examples/flows/pair.json
```

Only `-fetch-prefix` sends requests. It uses four fixed official paths, conditional ETags, a deadline and no redirects. A range must return HTTP 206 with the exact Content-Range and length. Full national files are never downloaded by this command. For an offline import replace `-fetch-prefix` with `-dir "$RAW"`. The directory must contain `trips.csv.gz.prefix`, `crosswalk.csv`, `names.csv` and `discarded.csv`. A saved snapshot directory can serve as `RAW`. For a locally supplied complete gzip use `trips.csv.gz` and matching independently reviewed pins with `bytes == object_bytes`. Full national ingestion has only synthetic test coverage.

The reader accepts one-to-one INE district mappings wholly inside a municipality with 1–32 zones. Shared, split, ambiguous and unnamed zones fail validation. Limits are 8 MiB for a compressed prefix, 320 MiB for a full local archive, 4 GiB decoded, 40 million rows and 4 KiB per trip record. Reference files are limited to 4 MiB, 1 MiB and 128 KiB respectively. All inputs are hashed before parsing. A full stream requires valid gzip termination and checksum. A deliberate prefix requires a truncated stream and contributes only newline-terminated records. The SHA-256 of a prefix authenticates those pinned bytes only. No checksum of the full national object has been verified.

## Example and replay evidence

The 1 April sample uses compressed bytes 0–4,194,303 from the 188,391,631-byte object. It contains 453,824 complete source rows and 67 decoded trailing bytes. Of the 23,209 internal rows, none have a flagged zone. Three zones were excluded nationally. Of the 2,400 ordered district-pair hour cells, 2,322 have at least one captured row and 78 have none. The prefix is not a random sample. It can miss additional strata for **every** pair.

```json
{"periodo":"00","origin":"0801901","destination":"0801902","status":"partial","source_rows":16,"expanded_trips":"869.762","trip_km":"1093.354"}
```

Use the same JSON requests over MCP stdio. Select `origin`, `destination` or `periodo` optionally, with `limit` 1–20 and `offset` from `next_offset`. The selection counts include every matching cell before pagination. Ordering is hour, origin, destination. The audit always describes the input.

Each read verifies the SHA-256 of the index against `snapshot_id` and all four raw inputs against the pins. Replay `evidence.query`. The query and page hashes cover compact Go JSON of the typed request and the page excluding `evidence` respectively. The [pair request](../examples/flows/pair.json) has output SHA-256 `f159c0de2c4a0f88a977953ee23f3314bd655f4a16ce5163045c13bae500e7e1`.

| Captured input | SHA-256 |
|---|---|
| Trip gzip prefix | `fb069e558e3ebee0013bb7bafd1479f6f4358ccefa93062dcd9cbc09f674aabf` |
| INE crosswalk | `7c95e27e6ef4d314749423928173451eefd8fdc618996ca40e1f90a776ce46b9` |
| Names | `42cbb4cb0fc7ade30be42157302562163cb301eee5a73037339533b22c122446` |
| Daily exclusions | `1dbe44d60e24bc9e627f5c413da323d04cb303e09bba48bf0e11ff215cbf9469` |
| Polygon range, verification only | `c8856d4ff1002b5a01e83f213c8e7303e8726c43ee9b830f0f8ef6416ba1ad6e` |

## Reuse

The [MITMA open data licence](https://movilidad-opendata.mitma.es/LICENCIA%20de%20datos%20abiertos%20del%20MITMA%2020201203.pdf) permits commercial and non-commercial reuse under conditions. Use [Datos abiertos MITMA](https://movilidad-opendata.mitma.es/) for raw data and [Basado en datos abiertos MITMA](https://movilidad-opendata.mitma.es/) for derived output. Retain revision and reuse metadata, keep displayed information current, preserve meaning, avoid implying endorsement and respect service capacity. Raw redistribution requires the same type of licence. Value-added derivatives may have other terms. The repository MIT licence covers code. No captured files are distributed with it.
