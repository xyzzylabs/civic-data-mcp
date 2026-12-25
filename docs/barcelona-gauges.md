# Barcelona mobility gauges

Use `read_mobility_gauges` for infrastructure context. It locates gauge IDs in an annual inventory and reports the publisher's monthly `Valor_IMD` by day type. The files provide no specific date, observation hour, operating interval, or event attribution. A bicycle counter cannot identify Bicing rides.

## Reproduce the April 2024 check

Ajuntament de Barcelona, Open Data BCN. Both annual CSVs were captured on 2026-12-18 and verified offline on 2026-12-24. The [operator manifest](../examples/gauges/inputs.json) pins the original bytes. Check publisher terms before redistribution. The repository excludes captured files.

| Annual input | Bytes | Records | SHA-256 |
| --- | ---: | ---: | --- |
| [Gauge inventory](https://opendata-ajuntament.barcelona.cat/data/dataset/2cdafd00-e37a-424e-a524-b551cd09052d/resource/f24b813b-f7ca-44fa-98e8-62efb35e72c5/download/2024_aforament_descripcio.csv) | 117,424 | 838 | `c4e086f988fa31582156a4f31dff5f60cd07be937eedfcd54e225da7c9e7e73b` |
| [Day-type profiles](https://opendata-ajuntament.barcelona.cat/data/dataset/a7a093f1-56ea-4766-a4ba-d6abad68d41d/resource/5b2c39d8-2f51-4fc5-9478-a479b77f9a48/download/2024_aforament_detall_valor.csv) | 1,879,630 | 50,280 | `44bde20ed8e49ff9b19642d3a005012f045c8eef3150a5475bcb8384a3370e1b` |

Set `RAW` to the directory containing the two original files. Use the same private `STORE` for import, CLI and MCP. The operator writes only to `$STORE/gauges`. Its result includes a reusable `request` with both table snapshot IDs. Existing stores containing the pair can skip import.

```sh
go build -trimpath -o bin/ ./cmd/civic-gauges ./cmd/civic ./cmd/civic-data-mcp
STORE=$(mktemp -d)
bin/civic-gauges -dir "$RAW" -manifest examples/gauges/inputs.json \
  -month 2024-04 -store "$STORE"
bin/civic -store "$STORE" read_mobility_gauges < examples/gauges/april-2024.json
bin/civic -store "$STORE" read_mobility_gauges < examples/gauges/circle.json
CIVIC_MOBILITY_STORE="$STORE" go test -count=1 -race ./internal/adapters/barcelona/gauges
```

For MCP, start `bin/civic-data-mcp -store "$STORE"` over stdio. Call `read_mobility_gauges` with the same JSON. Paths, URLs and import operations stay outside the tool arguments. Every read verifies both archives and their indexes, then replays the native tables. A digest mismatch fails the read. The receipt contains both input pins, access dates, transform version and SHA-256 values of the effective request and the page excluding `evidence`. Hashes use compact Go `encoding/json` output in struct order without a trailing newline.

## Read the result

- Match the edition year and trimmed `Id_aforament` as strings. Preserve leading zeros, hyphens and separate IDs at the same position. Duplicate trimmed IDs, duplicate month/day-type cells and unmatched profile IDs for the selected month fail validation. A missing profile leaves the inventory row present.
- Select an optional `gauge_id`, `gauge_type` (`traffic`, `bicycle` or `ring_road`), or `day_type` (`dilluns`, `laborables`, `divendres`, `dissabte` or `diumenge`). Day codes 1–5 follow that order. Treat these as source classes. Their exact calendar membership and averaging denominators remain unverified. Keep the native indicator separate by type. Do not sum categories, distribute values into hours or infer travel counts on a specific day.
- `numeric` includes zero. `unavailable` means `Mesura no disponible`, `blank` means an empty field and `absent` means no row for that day type. Only numeric values have `valor_imd`. `source_record` counts data records from 1, excluding the header, in the corresponding annual CSV.
- Provide `lat`, `lon` and `radius_m` together for an inclusive circle. The local distance approximation uses decimal degrees, mean latitude and an Earth radius of 6,371 km. Centres are bounded to 41.30–41.48 N and 2.05–2.25 E. Radius is 1–10,000 m. Annual points are inventory positions. Exact co-location does not establish one device. The ring-road inventory uses district and neighbourhood code `0`, retained as supplied.
- `summary` counts all matches before pagination. `with_values` counts IDs with at least one numeric value among the selected classes. `distinct_coordinates` counts unique numeric longitude/latitude pairs. Pages sort by trimmed ID with a default of 10 gauges and a maximum of 20. Pass `next_offset` as `offset`. Import limits are 4 MiB for the inventory, 16 MiB for profiles, 10,000 IDs and 600,000 profile rows. Use a registered edition with operator pins.

## Pinned development results

The [April page](../examples/gauges/april-2024.json) includes 838 gauge IDs at 821 distinct coordinate pairs. Trimming removed whitespace from 593 inventory keys. All 4,190 April cells matched, with 3,700 numeric values, 490 unavailable, no blanks or missing rows and no numeric zeros. Each of the 740 IDs with values had all five numeric classes. The other 98 IDs had five unavailable cells.

| Gauge type | Inventory IDs | IDs with values | Unavailable cells |
| --- | ---: | ---: | ---: |
| Traffic (`Trànsit`) | 395 | 345 | 250 |
| Bicycle (`Bicis`) | 381 | 334 | 235 |
| Ring road (`Rondes`) | 62 | 61 | 5 |

The first page hash is `fdedc688768d51162c6e8766c76bd593ca0267fd6fc602dc25085ac4959bd94d`. The [circle example](../examples/gauges/circle.json) selects bicycle gauges within 1 km of 41.39 N, 2.17 E and the April `dilluns` profile. It returns 53 matching IDs, 45 numeric values and 8 unavailable cells. Its first page hash is `9c89562a3fe21600e285a8cc750ad732998a4f03351f16eae96029ff4a4498c7`.
