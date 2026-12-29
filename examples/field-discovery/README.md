# Discover fields by name

Match field names to a caller-supplied dictionary of concept aliases. The command uses the Go standard library, reads one request from stdin and takes no arguments. Run the synthetic example from the repository root with Go 1.25 or newer.

```sh
GOPROXY=off go build ./examples/field-discovery
echo '{"schema":"field_query/v1","concepts":[{"id":"amount","aliases":["total_count","count"]}],"layers":[{"id":"a","fields":["TotalCount","Item_ID"]}]}' | ./field-discovery
```

```json
{"schema":"field_hits/v1","items":[{"id":"a","matched":["amount"]}]}
```

## Matching

Lowercase each ASCII name and remove every underscore. Compare the entire resulting name. For example, `TotalCount` and `_total__count_` match `total_count`. Neither `discount` nor `count_extra` matches `count`.

All aliases must be unique after normalization, even within one concept. A dictionary containing both `total_count` and `totalcount` is invalid. Distinct original field names may normalize to the same value. Each matched concept appears once per layer.

## Input and output limits

Supply one UTF-8 JSON object of at most 262,144 bytes including whitespace. All fields shown above are mandatory, unique and case-sensitive. Unknown fields, nulls, invalid values and trailing documents cause exit 1 with empty stdout and a generic message on stderr.

| Input | Limits |
| --- | --- |
| Concepts | 1–32 with distinct IDs |
| Aliases | 1–32 per concept, each matching `[a-z][a-z0-9_]{0,63}` |
| Layers | 0–64 with distinct IDs |
| Fields | 0–128 distinct original names per layer, each matching `[A-Za-z_][A-Za-z0-9_]{0,127}` |
| IDs | `[a-z][a-z0-9_-]{0,47}` |

Success writes one compact JSON object followed by LF. Items and matched IDs use ascending byte order. Every layer appears, including layers with empty `matched` arrays. Zero layers produce `"items":[]`. A name match alone cannot establish meaning, units or field quality. The command never reads field values or downloads data.

```sh
GOPROXY=off go test -count=1 -mod=readonly ./examples/field-discovery
GOPROXY=off go vet ./examples/field-discovery
```
