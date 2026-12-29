# Project count rows from CSV

This offline command reads one UTF-8 JSON object from stdin and takes no arguments. Run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go run -mod=readonly ./examples/count-table <<'JSON'
{"schema":"count_table/v1","csv":"arm,x,n,kind\nA,0,3,t\n","group":"arm","numerator":"x","denominator":"n","filter":{"column":"kind","value":"t"}}
JSON
```

Expected stdout

```json
{"schema":"count_rows/v1","rows":[{"group":"A","yes":0,"total":3}]}
```

- Limit the entire request to 1 MiB (1,048,576 bytes), including whitespace. All keys shown are mandatory and case-sensitive. Unknown keys, duplicates, nulls and trailing JSON are invalid.
- Supply comma-separated records with a unique header of at most 64 columns and 1–5,000 data records of the same width. Use LF or CRLF. Blank records are invalid. Quoted cells may contain commas and newlines.
- Header names, group values and both active filter settings must match `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`. Select distinct columns by exact header name.
- Set both filter strings to `""` to keep every row. Otherwise the filter cell must equal the supplied value exactly to match. No trimming or case folding occurs.
- Every row, including excluded rows, needs a valid group and canonical decimal integers satisfying `0 <= numerator <= denominator <= 1000000`. Signs, leading zeros except for `0`, fractions and missing counts are invalid.

Success writes compact JSON followed by LF. The output preserves input order and repeated groups. An empty match produces `"rows":[]`. Invalid input exits with status 1, empty stdout and a generic message on stderr. The command performs no aggregation, inference or external data access.
