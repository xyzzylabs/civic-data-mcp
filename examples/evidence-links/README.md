# Search records with evidence links

Search a caller-supplied collection in memory. The command uses only the Go standard library and takes no arguments. Run this synthetic example from the repository root.

```sh
GOPROXY=off go build ./examples/evidence-links
echo '{"schema":"link_query/v1","terms":["daily","Daily"],"records":[{"id":"sample","family":"office","title":"Daily total","text":"","locator":"tables/total","access":"fragment","requires":["table_notes","definitions"]}]}' | ./evidence-links
```

```json
{"schema":"evidence_links/v1","provider":"data","hits":[{"id":"sample","family":"office","locator":"tables/total","access":"fragment","matched_in":"title","requires":["definitions","table_notes"]}]}
```

## Input limits

Supply one UTF-8 JSON object on stdin, at most 262,144 bytes including whitespace. All keys shown above are required, case-sensitive and unique. Invalid input, including nulls, extra fields or trailing JSON, exits 1 with empty stdout and a generic message on stderr.

- Supply 1–16 nonblank terms of up to 128 UTF-8 bytes each. Terms must be distinct as decoded, before lowercasing. `["Daily","daily"]` is valid and `["daily","daily"]` is invalid.
- Supply 0–128 records with unique IDs. Each `id`, `family` and link target matches `[a-z][a-z0-9_-]{0,47}`. Each `locator` matches `[a-z][a-z0-9_/-]{0,95}` and serves only as a label.
- Each title and text may be empty or contain up to 8,192 UTF-8 bytes without control characters. Each `requires` array holds 0–16 distinct IDs, excluding the record's own ID. These rules apply even when links will be withheld.

## Access and matching

| Access | Searchable fields | Returned links |
| --- | --- | --- |
| `fragment` | Title first, then text | Supplied target IDs in ascending byte order |
| `metadata` | Title only, text must be empty | Always `[]` |
| `denied` | Skipped before matching, text must be empty | No hit |

Any term can match a literal substring after Go's `strings.ToLower`. Accents, punctuation and spaces matter. A record appears at most once. Hits are ordered by ID in ascending byte order. Success writes one compact JSON object followed by LF. Empty `hits` means no match in the searchable fields of this input.

The caller supplies an authorized projection, including any link targets safe to return. Links can refer to records from other providers. The command does not resolve them, open locators, check permissions or infer authority from a link.

```sh
GOPROXY=off go test -count=1 -mod=readonly ./examples/evidence-links
GOPROXY=off go vet ./examples/evidence-links
```
