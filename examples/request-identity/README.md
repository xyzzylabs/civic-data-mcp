# Compute request identities

This offline command derives a stable key for each supplied HTTPS URL. It never requests a URL, follows a redirect or prints an address. Run the synthetic example from the repository root with Go 1.26 or newer. The command takes no arguments.

```sh
GOPROXY=off go run -mod=readonly ./examples/request-identity <<'JSON'
{"schema":"request_identity/v1","entries":[{"id":"a","url":"https://example.org/a?q=1#page=5"}]}
JSON
```

Expected stdout

```json
{"schema":"request_identity_result/v1","entries":[{"id":"a","key":"fbf9e7d59fa55e67f51cd5203f8afb90734fc4bfbd8358fd0931af57da0a86b7"}]}
```

## Key semantics

After JSON decoding, discard the first literal `#` and everything after it. Hash the remaining UTF-8 bytes with SHA-256 and encode the result as lowercase hexadecimal. A percent-encoded `%23` stays in the input to the hash. Host spelling, path segments, trailing slashes, the query delimiter, parameter order and percent escape spelling all matter. Different IDs may share one key.

The key identifies a request string. It establishes neither content equality nor permission to fetch. The caller remains responsible for host and credential policy, including any sensitive query parameters.

## Input and output

- Supply exactly one UTF-8 JSON object on stdin, at most 1 MiB including whitespace. All keys shown are mandatory and case-sensitive. Duplicate or unknown keys, nulls and additional JSON are invalid.
- Supply 0–2,048 entries with unique IDs matching `^[a-z][a-z0-9_]{0,63}$`.
- Each complete URL, including its fragment, is limited to 2,048 UTF-8 bytes. Use the literal lowercase prefix `https://` and an ASCII hostname of up to 253 bytes. DNS labels must contain 1–63 letters, digits or hyphens, with no leading or trailing hyphen. Empty labels, localhost names, IP literals, credentials and ports are invalid.
- The whole URL must have valid percent escapes and contain no raw whitespace, control characters or backslashes.

Success writes one compact JSON object followed by LF with entries sorted by ID in ascending byte order. Empty input arrays produce `"entries":[]`. Invalid input exits with status 1, empty stdout and a generic message on stderr.
