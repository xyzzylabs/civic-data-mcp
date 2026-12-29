# Locate annual CSV records

This offline command returns byte ranges and SHA-256 digests for records identified by year and group. It reads one UTF-8 JSON object from stdin and takes no arguments. Run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go run -mod=readonly ./examples/annual-locators <<'JSON'
{"schema":"annual_locations/v1","csv":"year,genre,count\n2024,A,5\n","year":"year","group":"genre"}
JSON
```

Expected stdout

```json
{"schema":"annual_locations_result/v1","digest":"49197a9126b0d40b4c96aa9ff1ed43ae4c62b41d89787164701a18758fc89f5e","rows":[{"record":1,"year":2024,"group":"A","start":17,"end":25,"digest":"de4297d0777bb7cd570eade693baa80d892e1e218b1591fb7bd1da6f8c9ebff6"}]}
```

## Verify a record

Use the UTF-8 bytes of the decoded `csv` string. The top-level digest covers all those bytes, including the header and any final newline. Both digests use lowercase hexadecimal SHA-256.

Each `[start, end)` range uses zero-based byte offsets. Hash that exact slice to verify the row. The range excludes the outer LF or CRLF and preserves all other bytes, including quotes, escaped quotes, delimiters and embedded line breaks. In the example, bytes 17 through 24 contain `2024,A,5`. Avoid reserializing fields or changing line endings before verification.

Rows retain input order. The `record` number starts at 1 after the header. Quoted newlines do not advance it. The command checks structure and identity only. It does not interpret other columns or verify the source of the supplied bytes.

## Limits

- The entire request is limited to 1 MiB including whitespace. The decoded CSV is limited to 256 KiB. All keys shown are mandatory and case-sensitive. Duplicate or unknown keys, nulls and additional JSON are invalid.
- Supply comma-separated records with LF or CRLF, up to 64 unique nonempty header names and 1–5,000 data records of equal width. The final line break is optional. Blank records are invalid.
- Select two distinct columns by exact header name. Each year and group pair must be unique. Years are four ASCII digits from 1900 through 2100. Groups use 1–128 UTF-8 bytes with no surrounding whitespace or control characters. Comparison preserves case and Unicode spelling.

Success writes compact JSON followed by LF. Invalid input exits with status 1, empty stdout and a generic message on stderr.
