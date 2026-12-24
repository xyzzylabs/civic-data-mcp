# Barcelona road states and travel times

`read_traffic` reads a pinned month or a single `idTram`. It returns the monthly summary, gaps, one page of hourly counts and a replay receipt. Both CLI and MCP stdio use the same local reader. The optional inputs live under `<store>/traffic`. Import creates no panel, collector or scheduled job.

## Import and replay

Build the operator and reader. Set `captures` to the directory containing the five files named in [the April 2024 manifest](../examples/traffic/pins.json) and `store` to a private directory. Use the original capture bytes, including both CKAN responses. A later API response can differ even when the CSV has not changed.

```sh
go build -trimpath -o bin/ ./cmd/civic-traffic ./cmd/civic ./cmd/civic-data-mcp
for name in TRAMS ITINERARIS; do
  bin/civic-traffic -store "$store" -manifest examples/traffic/pins.json \
    -archive "$captures/2024_04_Abril_${name}_${name}.csv"
done
bin/civic -store "$store" read_traffic < examples/traffic/trams.json
bin/civic -store "$store" read_traffic < examples/traffic/itineraris.json
jq '. + {id_tram:"3",offset:64,limit:4}' examples/traffic/trams.json |
  bin/civic -store "$store" read_traffic
CIVIC_TRAFFIC_STORE="$store" go test -count=1 -v -run TestBarcelonaAprilTraffic ./internal/traffic
```

Each import emits a `read_traffic` request. Pass it unchanged to the CLI or as MCP arguments to `bin/civic-data-mcp -store "$store"`. Every replay verifies the native [snapshot](sources.md) manifests, source bytes and indexes, checks the field definitions against the data set and monthly distribution, then scans the source. It never fetches a URL. An import can leave individually verified snapshots if a later consistency check fails. No request is emitted on failure.

- The reader requires `road_clock` set to `Europe/Madrid`. The city labels `data` as a record date. The observed encoding is `YYYYMMDDhhmmss` without offset. Local time is an assumption. Ambiguous and nonexistent hours are excluded. `first_label` and `last_label` are original timestamps, including no-data records.
- Set `offset` to elapsed hours from local month start and `limit` to 1–20. Follow `next_offset` when present. Hour starts include the assumed UTC offset. Gap ends are exclusive. `no_rows` distinguishes absent reports from `no_current` hours containing only unusable reports. One current observation suffices for presence. No interpolation or forecast fills gaps.
- An optional `id_tram` selects an exact numeric string and preserves leading zeroes. TRAMS additionally returns the selected line as longitude/latitude pairs when available. Missing or invalid lines remain unlocated. Geometry counts cover the full reference. `missing_ids` covers the selection. The reference has no verified effective date or direction for April.
- Monthly summaries and gaps cover the entire selection regardless of page length. Both sources count observations. They cannot establish vehicle volumes, exposure at a venue or causality. Each native input is limited to 48 MiB and 2.5 million rows. The reader permits 4,096 IDs and 16 KiB per coordinate field. Duplicate road keys, repeated ID/timestamp pairs, unknown states and unexpected availability flags fail closed.

## Interpretation and independent April checks

The historical TRAMS definitions identify `estatActual`. The real-time legend supplies the provisional interpretation of the codes. Keep `0` as no data, `1–5` as ordinal levels and `6` as a separate closure. `current_rows` includes closures. `level_rows` excludes them. Do not average state codes. Only `estatActual` contributes. `estatPrevist` is excluded.

For ITINERARIS only positive `tempsActual` seconds with `infoDisponible=1` qualify. `unavailable_positive` is a subset of `unavailable`. The reader ignores `tempsPrevist`, `tempsRecorregutFutur`, `factorReferenciaActual` and `tendencia`. A shared `idTram` name and overlapping numbers provide insufficient evidence of the same historical segment. Geometry is rejected for this diagnostic. Use individual IDs for meaningful duration comparisons.

| April 2024 measure | TRAMS | ITINERARIS |
|---|---:|---:|
| Raw rows | 1,716,232 | 252,564 |
| Distinct IDs with any report | 532 | 78 |
| Distinct IDs with current observations | 414 | 51 |
| Current observations | 954,120 | 137,174 |
| Hours with current observations | 581 / 720 | 581 / 720 |
| Missing hours | 139 | 139 |

- TRAMS has 762,112 no-data records, 930,169 ordinal levels and 23,951 closures. The reference has 527 valid lines. IDs 535–539 lack a match. 940,542 current rows have a usable line.
- ITINERARIS has 64,760 unavailable records, including 25,784 with a positive time. Another 50,630 available records have a nonpositive time. Accepted times range from 79 to 5,062 seconds.
- Both sources have the same gaps under the local clock assumption. No rows appear from 3 April 16:00 to 8 April 14:00 or from 18 April 12:00 to 19 April 09:00. The cause is unknown. Treat the two series as related diagnostics.

The receipt contains the exact request, input URLs, access dates, byte counts, SHA-256 digests and transform. `request_sha256` hashes compact Go JSON for the typed request. `output_sha256` hashes the typed result before that field is set. Replay `evidence.request` with the same snapshots and compare the output hash. The default [TRAMS](../examples/traffic/trams.json) and [ITINERARIS](../examples/traffic/itineraris.json) results follow.

```text
TRAMS       3adfa0e9eee017064c8cd485a985cd68ad201c5df287375d651396554a7bcbd0
ITINERARIS  e755340aceea5f119d4a235b2b7a87bf9a4c25d11e57c3c693fa9a5977acc645
```

## Source register

Ajuntament de Barcelona, Open Data BCN. Captured 2026-12-18 and verified offline 2026-12-24. The saved TRAMS and ITINERARIS package metadata declare CC BY 4.0. Geometry terms were not independently verified. Keep captures private and review terms before redistribution. The project license covers code.

| Resource | Bytes | SHA-256 |
|---|---:|---|
| [TRAMS](https://opendata-ajuntament.barcelona.cat/data/dataset/8319c2b1-4c21-4962-9acd-6db4c5ff1148/resource/ebd1208f-1a33-4376-90a0-cf33b91aa257/download) | 39,124,965 | `978e649ed013c97c264c0787b5d7915bc3d2d2120b58b650daef53529f8066f8` |
| [TRAMS dictionary](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=8319c2b1-4c21-4962-9acd-6db4c5ff1148) | 145,863 | `822f777dc343f0cedbd38db7771a0ac91257f55f79f3bcb7765642a0c1ec4a46` |
| [Road segment polylines](https://opendata-ajuntament.barcelona.cat/data/dataset/1090983a-1c40-4609-8620-14ad49aae3ab/resource/1d6c814c-70ef-4147-aa16-a49ddb952f72/download) | 134,811 | `fb7ea1179f40fc7f173868a53a4fd519e447a328266767219726c7b7679bd045` |
| [ITINERARIS](https://opendata-ajuntament.barcelona.cat/data/dataset/1dffc2aa-882e-4765-bb98-9f77e1b21d4a/resource/7da75b0b-4b46-4a92-a98b-94ae1e486b8f/download) | 8,461,386 | `e66f0d370bf6bca62c43a21ef88fcc8f35e8a620f8fe7d01c1a66cd578c4a096` |
| [ITINERARIS dictionary](https://opendata-ajuntament.barcelona.cat/data/api/3/action/package_show?id=1dffc2aa-882e-4765-bb98-9f77e1b21d4a) | 138,939 | `3714d6a1f25af04a864107d19a1c7032bcd667a7b1b3af3f9e295b5c1dfe23f7` |
