# Project annual counts from CSV

This offline command reads one UTF-8 JSON object from stdin and takes no arguments. Run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go run -mod=readonly ./examples/annual-counts <<'JSON'
{"schema":"annual_table/v1","csv":"year,genre,count\n2024,A,5\n2023,A,\n2022,A,0\n","year":"year","group":"genre","count":"count"}
JSON
```

Expected stdout

```json
{"schema":"annual_rows/v1","rows":[{"year":2024,"group":"A","count":5,"record":1},{"year":2023,"group":"A","count":null,"record":2},{"year":2022,"group":"A","count":0,"record":3}]}
```

## Input limits

- The entire request is limited to 1 MiB including whitespace. The decoded CSV is limited to 256 KiB. All JSON keys shown are mandatory and case-sensitive. Unknown keys, duplicates, nulls and additional JSON are invalid.
- Supply comma-separated records with LF or CRLF, up to 64 unique nonempty header names and 1–5,000 data records of equal width. Blank records are invalid. Quoted cells may include commas and newlines.
- Select three distinct columns by exact header name. Other columns are ignored. Each year and group pair must be unique.
- Years are four ASCII digits from 1900 through 2100. Groups use 1–128 UTF-8 bytes with no surrounding whitespace or control characters. Comparison preserves case and Unicode spelling.
- Counts are unsigned decimal integers from 0 through 1,000,000,000 without leading zeros except for `0`. Only an empty count cell produces JSON `null`. Whitespace, the text `null` and an absent column are invalid.

## Output

Rows retain input order. The `record` field counts logical data records from 1, excluding the header. Embedded newlines inside a quoted field do not advance the record number. No totals are calculated and missing counts remain missing.

Success writes compact JSON followed by LF. Invalid input exits with status 1, empty stdout and a generic message on stderr.
