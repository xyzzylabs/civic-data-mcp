# Point neighbours

This standalone Go command finds the nearest target and every target within a radius for each origin. It uses only the standard library and runs offline. From the repository root, build and run a synthetic query.

```sh
go build ./examples/point-neighbours
echo '{"schema":"point_query/v1","radius_m":150,"origins":[{"id":"a","lat":0,"lon":0}],"targets":[{"id":"b","lat":0,"lon":0.001}]}' | ./point-neighbours
```

```json
{"schema":"point_matches/v1","rows":[{"id":"a","nearest":"b","distance_mm":111195,"matches":[{"id":"b","distance_mm":111195}]}]}
```

## Input

Pass no arguments. Supply one UTF-8 JSON object per line on stdin, up to 16 MiB per line excluding the line ending. All fields are required. Keys are case-sensitive. Unknown fields, duplicate keys, nulls and trailing JSON are invalid.

- `schema` must be `point_query/v1`.
- `radius_m` is an integer from 1 to 10,000 metres.
- `origins` contains 1–3,000 points. `targets` contains 1–50,000 points.
- Each point has a string `id` matching `[A-Za-z0-9_-]{1,64}` and finite numeric coordinates in degrees. Latitude `lat` ranges from −90 to 90 and longitude `lon` from −180 to 180, inclusive. IDs must be unique within each layer. Coincident points and IDs shared across layers are allowed.

## Output and limits

Each valid query produces one LF-terminated JSON object on stdout. Rows follow lexicographic origin ID order. Each row gives the globally nearest target ID and its distance, even when `matches` is empty. Matches include every target whose rounded distance is at most `radius_m × 1000`. Both nearest selection and match order use integer millimetres first, then lexicographic target ID.

The calculation uses the haversine formula on a sphere of radius 6,371,000 metres. It clamps the haversine to [0, 1] and rounds to the nearest millimetre with half ties up. Millimetres express the output resolution. Coordinates and trigonometry use floating point, and the spherical model omits ellipsoidal effects.

The command compares every pair and sorts each origin's matches separately. It writes one origin at a time after validating the full query. Dense queries can produce very large output lines. An invalid query stops the stream with a nonzero exit and a generic message on stderr. No output is written for that query. Earlier responses remain valid.

```sh
go test -count=1 -mod=readonly ./examples/point-neighbours
go vet ./examples/point-neighbours
```
