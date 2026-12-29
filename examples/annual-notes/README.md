# Project annual notes from CSV

This offline command reads one UTF-8 JSON object from stdin and takes no arguments. Run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go run -mod=readonly ./examples/annual-notes <<'JSON'
{"schema":"annual_notes/v1","csv":"year,genre,note\r\n2024,A,\"First line\r\n\r\nSecond \"\"part\"\"\"\r\n2025,B,\r\n","year":"year","group":"genre","note":"note"}
JSON
```

Expected stdout

```json
{"schema":"note_rows/v1","rows":[{"record":1,"year":2024,"group":"A","note":"First line\n\nSecond \"part\""},{"record":2,"year":2025,"group":"B","note":null}]}
```

## Input limits

- The entire request is limited to 1 MiB including whitespace. The decoded CSV is limited to 256 KiB. All keys shown are mandatory and case-sensitive. Duplicate or unknown keys, nulls and additional JSON are invalid.
- Supply comma-separated records with LF or CRLF, up to 64 unique nonempty header names and 1–5,000 data records of equal width. Blank records are invalid. Select three distinct columns by exact header name. Other columns are ignored.
- Each year and group pair must be unique. Years are four ASCII digits from 1900 through 2100. Groups use 1–128 UTF-8 bytes with no surrounding whitespace or control characters. Comparison preserves case and Unicode spelling.
- Only an empty note cell produces JSON `null`. The text `0` and `null` remain strings. Quote notes containing commas, line breaks or double quotes. Escape a double quote by doubling it.
- The CSV reader converts CRLF to LF. The 1,024-byte limit applies to the decoded UTF-8 note, including spaces and line breaks. Blank lines within a note are preserved. Whitespace-only notes and all control characters except LF are invalid, including tabs and standalone CR.

## Output

Rows retain input order. The `record` field counts logical data records from 1, excluding the header. Newlines inside quoted cells do not advance the record number. The command preserves note text without trimming or interpretation.

Success writes compact JSON followed by LF. Invalid input exits with status 1, empty stdout and a generic message on stderr.
