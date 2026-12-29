# Compare source digests offline

Compare two caller-selected observations of a data source. Use previously authorized local digests. The command reads no source files and makes no requests.

## Run the synthetic example

From the repository root with Go 1.25 or newer, run the following commands.

```sh
GOPROXY=off go build ./examples/source-changes
./source-changes < examples/source-changes/example.json
```

```json
{"schema":"source_change/v1","id":"alpha","kind":"data","coverage":"complete","changes":["credit"]}
```

The [integration test](pack_test.go) selects the synthetic readings from the [local source pack](../packs/local-pack.json). It imports and reloads two verified snapshots in a temporary directory, changing only the synthetic publisher name. It hashes the exact payload bytes for `content` and the UTF-8 bytes of the publisher field for `credit`. It checks both pairs against [example.json](example.json). This narrow attribution choice applies only to the fixture.

## Contract

Pass no arguments. Supply exactly one UTF-8 JSON object on stdin, at most 262,144 bytes including whitespace. All keys are required, case-sensitive and unique. Extra fields, nulls and trailing JSON are rejected. Invalid input exits nonzero with empty stdout and a generic message on stderr.

| Field | Accepted value |
| --- | --- |
| `schema` | `compare_source/v1` |
| `id` | Opaque ASCII token matching `[a-z][a-z0-9_-]{0,47}` |
| `coverage` | `complete` or `incomplete` |
| `before`, `after` | Objects with exactly `content` and `credit`. Both values must be 64 lowercase hexadecimal SHA-256 characters. |

Success emits one compact, LF-terminated `source_change/v1` object with the supplied ID and coverage, fixed `kind` of `data` and a `changes` array. Complete comparisons list only differing fields, in content then credit order. Incomplete comparisons still validate both pairs and return `[]`. That empty list conveys no conclusion about equality.

## Trust boundary

The caller selects comparable versions, checks coverage and uses consistent bytes and attribution rules across both versions. The comparator checks syntax and equality only. It cannot verify the original bytes, provenance, coverage or rights. Access withdrawal is separate from source changes. Check authorization independently before every use. The observation grants no permission and triggers no action.

```sh
GOPROXY=off go test -count=1 -mod=readonly ./examples/source-changes
GOPROXY=off go vet ./examples/source-changes
```
