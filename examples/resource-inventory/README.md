# Project a resource inventory

This offline command reads one UTF-8 JSON object from stdin and takes no arguments. It sorts caller-supplied catalogue entries by ID and replaces each address with its SHA-256 digest. It never fetches a resource or follows a redirect.

Run the synthetic example from the repository root with Go 1.26 or newer.

```sh
GOPROXY=off go run -mod=readonly ./examples/resource-inventory <<'JSON'
{"schema":"resource_inventory/v1","resources":[{"id":"item-1","name":"2024.csv","format":"CSV","url":"https://example.org/1"}]}
JSON
```

Expected stdout

```json
{"schema":"resource_inventory_result/v1","items":[{"id":"item-1","name":"2024.csv","format":"CSV","url_sha256":"18c17418f5ad82f063ef70de0bd2d3e70f46d701025a3c07870b844c5ef90448"}]}
```

## Input limits

- Supply at most 1 MiB including whitespace and 0–1,024 resources. All keys shown are mandatory and case-sensitive. Duplicate or unknown keys, nulls and additional JSON are invalid.
- IDs must be unique and match `^[a-zA-Z0-9_-]{1,80}$`. Names must be nonempty, free of surrounding whitespace and at most 256 UTF-8 bytes. The format string may use up to 32 UTF-8 bytes. Both fields preserve case and reject control characters and embedded addresses with a `scheme://` prefix.
- Supply an absolute HTTPS URL of at most 2,048 UTF-8 bytes with a nonempty host. Credentials, whitespace, query strings and fragments are invalid, including empty query or fragment markers.

## Interpreting a digest

The digest covers the exact UTF-8 bytes of the URL after JSON decoding. Alternate JSON escapes for the same string yield the same digest. Changes in case or percent encoding can change it. The command performs no URL normalization, DNS lookup, content verification or availability check. A digest identifies an address string and cannot establish whether the underlying data changed.

Success writes one compact JSON object followed by LF. IDs sort in ascending byte order. An empty inventory produces `"items":[]`. Invalid input exits with status 1, empty stdout and a generic message on stderr.
