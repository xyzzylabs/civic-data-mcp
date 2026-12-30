# Check a payload prefix

This offline command checks whether a short byte prefix resembles the declared format. It takes no arguments and reads one JSON object from stdin. It never opens a file, requests a URL, extracts an archive or returns the supplied bytes.

Run the synthetic example from the repository root with Go 1.26 or newer. The prefix encodes a CSV header with two columns, `id` and `name`, followed by LF.

```sh
GOPROXY=off go run -mod=readonly ./examples/payload-kind <<'JSON'
{"schema":"payload_kind/v1","kind":"csv","prefix":"aWQsbmFtZQo="}
JSON
```

Expected stdout

```json
{"schema":"payload_kind_result/v1","route":"accept"}
```

## Routing rules

| Kind | Condition for `accept` |
| --- | --- |
| `csv` | Skip one optional UTF-8 BOM and leading ASCII whitespace. The first nonblank physical line contains a comma, tab or semicolon. Its first nonspace byte is neither `<`, `{` nor `[`. The entire prefix is free of NUL bytes. |
| `pdf` | The first five bytes are `%PDF-`. |
| `zip` | The first four bytes are hex `50 4b 03 04`. |
| `station` | The first line begins with 11 uppercase ASCII letters or digits, four year digits, a month from `01` to `12`, then four uppercase ASCII letters or digits. The entire prefix is free of NUL bytes. |

A mismatch returns `review`, including when the prefix ends before the required signature. Both routes exit successfully with one compact JSON object followed by LF. A matching prefix alone cannot establish file integrity, safety or completeness.

## Input limits

- Supply at most 1 MiB of UTF-8 JSON including whitespace. All three keys are mandatory and case-sensitive. Duplicate or unknown keys, nulls, other schemas or kinds, and additional JSON are invalid.
- Encode 1–8,192 bytes as canonical standard Base64 with required padding and no whitespace. The decoded prefix can be binary or end partway through a UTF-8 character.
- Invalid requests exit with status 1, empty stdout and a generic message on stderr.
