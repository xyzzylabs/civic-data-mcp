# Project selected annual metrics

This offline command converts a long CSV into one row per observed year and group. It reads one UTF-8 JSON object from stdin and takes no arguments. Run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go run -mod=readonly ./examples/annual-panel <<'JSON'
{"schema":"annual_panel/v1","csv":"year,g,metric,v\n2025,A,qty,4\n2025,B,qty,\n","year":"year","group":"g","metric":"metric","value":"v","select":["qty","rooms"]}
JSON
```

Expected stdout

```json
{"schema":"annual_panel_result/v1","rows":[{"year":2025,"group":"A","values":[4,null],"records":[1,0]},{"year":2025,"group":"B","values":[null,null],"records":[2,0]}],"ignored":[]}
```

## Reading the result

Rows sort by year and then by the UTF-8 bytes of the group. Both arrays follow the supplied `select` order. Record numbers start at 1 after the header. Newlines in quoted cells do not advance the record number.

| Selected metric | `values` entry | `records` entry |
| --- | --- | --- |
| Present with a count | Integer, including zero | Positive record number |
| Present with an empty value | `null` | Positive record number |
| Absent for this year and group | `null` | `0` |

Unselected metrics contribute their record numbers to `ignored` in ascending order. Their values are opaque. A pair with only unselected metrics still produces a row. The command creates no unobserved year and group pairs and performs no aggregation or imputation.

## Input limits

- The entire request is limited to 1 MiB including whitespace. The decoded CSV is limited to 256 KiB. All keys shown are mandatory and case-sensitive. Duplicate or unknown keys, nulls and additional JSON are invalid.
- Supply comma-separated records with LF or CRLF, up to 64 unique nonempty header names and 1–5,000 data records of equal width. Blank records are invalid. Select four distinct columns by exact header name.
- Each year, group and metric combination must be unique, including unselected metrics. Years are four ASCII digits from 1900 through 2100.
- Supply 1–16 distinct metric names in `select`. Group and metric names use 1–128 UTF-8 bytes without surrounding whitespace or control characters. Comparison preserves case and Unicode spelling.
- A selected value must be empty or an unsigned decimal integer from 0 through 1,000,000,000 without leading zeros except for `0`. Spaces, signs, fractions and the text `null` are invalid.

Success writes compact JSON followed by LF. Invalid input exits with status 1, empty stdout and a generic message on stderr.
