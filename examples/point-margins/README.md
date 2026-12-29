# Point margins

Find all targets up to a fixed distance beyond a radius. The standalone command runs [point-neighbours](../point-neighbours/README.md) once per query over its public NDJSON protocol. Supply the absolute path to a trusted local executable as the only argument. Input cannot select a program or a file.

## Run offline

From the repository root with Go 1.26 or newer, build both commands in a fresh directory. This example uses a 100 m radius and a 10 m margin.

```sh
bin=$(mktemp -d)
GOPROXY=off go build -mod=readonly -o "$bin/" ./examples/point-neighbours ./examples/point-margins
"$bin/point-margins" "$bin/point-neighbours" <<'NDJSON'
{"schema":"point_margin_query/v1","radius_m":100,"margin_m":10,"origins":[{"id":"a","lat":0,"lon":0},{"id":"b","lat":0,"lon":1}],"targets":[{"id":"east","lat":0,"lon":0.0008993216059187306},{"id":"west","lat":0,"lon":-0.0008993216059187306},{"id":"outer","lat":0,"lon":1.0009442876862147}]}
NDJSON
```

```json
{"schema":"point_margins/v1","radius_m":100,"margin_m":10,"rows":[{"id":"a","nearest":"east","distance_mm":100000,"offset_mm":0,"candidates":[{"id":"east","distance_mm":100000,"offset_mm":0},{"id":"west","distance_mm":100000,"offset_mm":0}]},{"id":"b","nearest":"outer","distance_mm":105000,"offset_mm":5000,"candidates":[{"id":"outer","distance_mm":105000,"offset_mm":5000}]}]}
```

Both targets tied at 100 m appear for `a`. The nearest target for `b` lies 5 m outside the original radius. For each nearest target and candidate, `offset_mm = distance_mm - 1000 × radius_m`. Negative values are inside, zero is on the boundary and positive values are outside.

## Contract and limits

- Send one UTF-8 JSON object per line. All keys shown are mandatory and case-sensitive. Duplicate keys, extra fields, nulls and trailing JSON fail validation.
- Use integer metres. The radius is 1–10,000, the margin is 0–1,000 and their sum must be at most 10,000. The sum is the inclusive radius sent to the child.
- Supply 1–3,000 origins and 1–50,000 targets. Each point has a unique ID within its layer matching `[A-Za-z0-9_-]{1,64}`, numeric latitude in [−90, 90] and longitude in [−180, 180] degrees. Coordinates may repeat.
- Rows follow origin ID order. Candidates include all returned matches in the widened radius, ordered by rounded distance in millimetres and then ID. If no target is in range, `candidates` is empty and the child supplies one global nearest target, breaking ties by ID.
- Each input and re-encoded query is limited to 16 MiB excluding the line ending. The child has a 30-second execution deadline and a one-second pipe cleanup limit. Its single LF-terminated response may take at most 16 MiB. The output limit is 32 MiB per line including LF.
- A failed child, stderr output, malformed or inconsistent reply, or exceeded limit stops the stream with a generic error. The command validates each response before writing it. Earlier valid lines remain on stdout.

The wrapper checks row coverage, known IDs, distances, ordering, uniqueness and agreement with the nearest target. The trusted child owns geometry, rounding and completeness. A plausible wrong distance or omitted non-nearest candidate cannot generally be detected from the response alone.

```sh
go test -count=1 -mod=readonly ./examples/point-margins
go vet ./examples/point-margins
```
