# Research handoff

The offline Civic CLI verifies a [source package](source-packages.md) against the original private store. It exports two files for Research Engine. A consumer can implement this boundary with JSON and SHA-256, with no dependency on Civic code.

## Produce the pair

Run from the checkout. Use a private parent directory and a fresh destination. Set `store` to the store that built the package and `package_id` to the digest from the build receipt.

```sh
civic=bin/0.57.0-rc.1/civic
work=$(mktemp -d)
jq -nc --arg package_id "$package_id" '{package_id:$package_id}' |
  "$civic" -store "$store" export_source_handoff -out "$work/handoff"
```

This command runs the same offline verification as `read_source_package`. It checks the ZIP digest and reconstructs the package against the store, including any current direct grants. It reads the exact manifest member bytes from the verified ZIP. An existing output directory, corrupt input or failed verification stops export. Only the full offline CLI writes this pair. There is no MCP file writer, network request, transfer or publication.

## Wire contract

- [manifest.json](../examples/research-handoff/manifest.json) is the existing `civic-source-package/v1` ZIP member, byte for byte. Hash the raw bytes before decoding. Do not reformat, normalize Unicode or line endings, remove whitespace or append a newline.
- [receipt.json](../examples/research-handoff/receipt.json) is a UTF-8 JSON object with exactly the following five string fields. The CLI also prints the receipt. The pair in this repository is synthetic.

| Field | Meaning |
| --- | --- |
| `schema` | Literal `civic-source-handoff/v1` |
| `package_id` | SHA-256 of the entire original ZIP, 64 lowercase hex characters |
| `manifest_sha256` | SHA-256 of the exact exported manifest, 64 lowercase hex characters |
| `producer_version` | Version string of the Civic verifier, which can differ from the original builder |
| `verified_at` | Verification time in UTC, RFC 3339 with a trailing `Z`. Use the source fields for access dates. |

A consumer should require both files, bound the manifest to 2 MiB, reject invalid JSON, duplicate keys, unsupported schemas and digest mismatches, and compare the package ID with any independently expected ID. Treat labels and publisher text as data. Never follow URLs or open paths in a manifest automatically. No asset, ZIP, absolute store path, document or store is part of the transfer. Any `assets/<digest>.jpg` strings in the member are inert, ZIP-relative identifiers.

## What survives

Read `items` by unique `key`, one row per label. Equal asset digests across labels still represent separate uses. Preserve all rows, even when a label has no available file.

- `included` identifies a file selected for the private ZIP. The pair contains no media. Preserve its SHA-256, capture ID, source links, license, author, attribution and rights fields where present. `archive_image` and `orthophoto` carry different source records. Preserve mosaic periods and distinguish work dates, upload dates, access dates and event dates.
- `missing`, `metadata_only` and `rights_review_required` are unresolved. Retain the reason and any available evidence. An absent asset cannot establish an observation.
- `replacement` identifies a different image selected by the operator. Keep the original metadata in `excluded_archive_image`, the exclusion reason, replacement capture and rationale. Never infer that prior edits or a film used the replacement.
- `permission_image` records a project-specific `direct_permission` with credit, use, terms, document digest and delivery digest. The excluded description may also be present. Review the project and rights fields before sharing even this metadata. Do not infer a public license.

The receipt is an unsigned statement by the Civic operator. The consumer can verify the manifest digest locally. Independent package replay requires the original ZIP and Civic store, including capture evidence, image bytes, any direct correspondence and the current ledger. The ZIP also contains a rendered `CREDITS.txt` and replay pins that are outside this exchange. Keep the original structured credits and source URLs. Nothing here establishes a right to use media, a match to another production's files or ongoing validity after a later rights decision. For a fresh check, export again to a new directory.
