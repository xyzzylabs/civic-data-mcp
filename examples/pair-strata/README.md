# Group rows by keys and numeric intervals

This offline command assigns one group to each row in a single request. Build and run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go build ./examples/pair-strata
echo '{"schema":"strata_request/v1","rows":[{"id":"c","keys":["k1","m1"],"values":[39,7]},{"id":"b","keys":["k1","m1"],"values":[35,5]},{"id":"a","keys":["k1","m1"],"values":[32,7]}],"widths":[10,1]}' | ./pair-strata
```

```json
{"schema":"strata_result/v1","rows":[{"id":"a","group":"a"},{"id":"b","group":"b"},{"id":"c","group":"a"}]}
```

Rows share a group when their ordered keys and all their numeric bin indices agree. Each index is the integer quotient of the value and the corresponding width. The first interval starts at zero and each interval excludes its upper endpoint. Here, 32 and 39 both fall in [30, 40). Rows `a` and `c` also agree on the second index, 7. Row `b` has second index 5.

## Contract

- Pass no arguments. Supply exactly one UTF-8 JSON object on stdin, at most 262,144 bytes including whitespace. All fields shown are required, unique and case-sensitive. Nulls, extra fields, unsupported schemas and trailing documents are invalid.
- Supply 2–512 rows with unique IDs. Row IDs and keys match `[a-z][a-z0-9_-]{0,47}`. Each row has 1–6 keys in order. Keys may repeat.
- Supply 0–6 values per row and exactly one width per value column. All rows must have the same key count and the same value count. Values range from 0 to 1,000,000,000 and widths from 1 to 1,000,000,000 inclusive. Use integer JSON notation without decimals or exponents.
- For exact keys alone, set every `values` array and the request's `widths` array to `[]`.
- Success writes one compact JSON object followed by LF. Rows are in ascending byte order by ID. The smallest ID in each group labels all its members, including singletons. Labels can change when membership changes. The command does not select pairs or infer widths.
- Invalid input exits 1 with empty stdout and a generic message on stderr.

```sh
GOPROXY=off go test -count=1 -mod=readonly ./examples/pair-strata
GOPROXY=off go vet ./examples/pair-strata
```
