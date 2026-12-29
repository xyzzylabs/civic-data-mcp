# Pair counts from a long CSV table

Use this offline command when two indicators occupy separate records for the same group. It reads one UTF-8 JSON object from stdin and takes no arguments. Run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go run -mod=readonly ./examples/long-counts <<'JSON'
{"schema":"long_counts/v1","csv":"genre,metric,value\nA,sold,3\nA,capacity,4\n","group":"genre","indicator":"metric","value":"value","numerator":"sold","denominator":"capacity","ignore":["percent"],"labels":[{"raw":"A","group":"a"}]}
JSON
```

Expected stdout

```json
{"schema":"long_rows/v1","rows":[{"group":"a","yes":3,"total":4,"yes_record":1,"total_record":2}],"ignored":[]}
```

## Input

- The whole request is limited to 1 MiB including whitespace. The decoded CSV is limited to 256 KiB. All keys shown are mandatory and case-sensitive. Duplicate or unknown keys, nulls and additional JSON are invalid.
- Supply comma-separated CSV with LF or CRLF, a unique header of at most 64 columns and 1–5,000 data records of equal width. Blank records are invalid. Quoted cells may contain commas and newlines.
- Select three distinct columns by name. Other columns are ignored. Header names, selectors, raw labels and indicators are exact Unicode strings of 1–128 UTF-8 bytes with no surrounding whitespace or control characters. No trimming, case folding or Unicode normalization occurs.
- Map every raw group exactly once in `labels` (1–128 entries). Output group IDs must be unique and match `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`.
- The numerator, denominator and up to 32 ignored indicators must all be distinct. Only declared indicators are accepted. Ignored records still need a declared group and may contain any value, including an empty field.
- Each group must have exactly one count for each selected indicator. Counts are canonical decimal integers with `0 <= yes <= total <= 1000000`. Zero over zero is valid. Missing values, signs, leading zeros except for `0`, fractions and repeated selected cells are invalid.

## Output

Rows follow the supplied label order. Record numbers start at 1 after the header and count logical CSV records, including ignored ones. A quoted newline does not advance the record number. `ignored` lists skipped record numbers in ascending order.

Success writes one compact JSON object followed by LF. Invalid input exits with status 1, empty stdout and a generic message on stderr. The command returns no raw CSV and performs no aggregation, imputation or inference.
