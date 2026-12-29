# Search local records

Search a caller-supplied collection in memory. The command uses the Go standard library, takes no arguments and reads one JSON object. Build and run the synthetic example from the repository root.

```sh
GOPROXY=off go build ./examples/local-leads
echo '{"schema":"lead_query/v1","terms":["Repair","repair"],"records":[{"id":"register","title":"Repair total","text":"","family":"office","measure":"total","locator":"tables/register","access":"metadata"}]}' | ./local-leads
```

```json
{"schema":"lead_page/v1","provider":"data","hits":[{"id":"register","family":"office","measure":"total","locator":"tables/register","access":"metadata","matched_in":"title"}]}
```

## Input limits

- Supply at most 256 KiB (262,144 bytes) of UTF-8 JSON, including whitespace. All keys shown above are required, unique and case-sensitive. Nulls, additional fields and trailing documents are invalid.
- Supply 1–16 nonblank terms of up to 128 UTF-8 bytes each. Uniqueness uses the original decoded strings before lowercasing. `["Repair","repair"]` is valid. Both `["repair","repair"]` and `["repair","\u0072epair"]` repeat a term and fail.
- Supply 0–128 records with unique IDs. Each `id`, `family` and `measure` matches `[a-z][a-z0-9_-]{0,47}`. Each `locator` matches `[a-z][a-z0-9_/-]{0,95}`. Use opaque identifiers and locator labels safe to return. The command never opens a locator.
- Each title and text can be empty or contain up to 8,192 UTF-8 bytes without control characters. Access must be `fragment`, `metadata` or `denied`. The latter two require empty text. Denied records may have titles.

## Matching and output

The command validates every record and skips denied records before searching. It applies Go's `strings.ToLower` to terms and searchable fields, then checks literal substrings. Accents, punctuation and spaces matter. There is no stemming, transliteration or Unicode normalization.

Any matching term yields one hit per record. Title matches take precedence over fragment text matches. Metadata records contribute title matches only. Results are ordered by ascending ID. A successful response is one compact JSON object followed by LF. Empty `hits` means no match in the searchable fields of this input. It cannot establish absence elsewhere.

Access labels come from the caller. The command cannot verify authorization. Invalid input exits 1 with empty stdout and a generic message on stderr.

```sh
GOPROXY=off go test -count=1 -mod=readonly ./examples/local-leads
GOPROXY=off go vet ./examples/local-leads
```
