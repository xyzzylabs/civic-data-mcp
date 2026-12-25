# Compare versions and replay a portable receipt

Use [`source_history`](source-history.md) to track publisher directory records and inspect value changes across saved portal queries or pinned tables. For installed snapshots, `diff_versions` also returns a portable evidence receipt.

## Compare two installed snapshots

Use `diff_versions` through the local CLI or MCP. Both IDs must belong to the same dataset, publisher, origin (synthetic or real) and, for local packs, city. A catalogue record cannot be paired with an observation table even if the dataset IDs match. The first snapshot is the baseline. A positive delta means the second snapshot contains more rows. Access dates alone cannot order publications.

```sh
civic -store DIR diff_versions < diff.json > result.json
jq '{evidence_id}' result.json > lookup.json
civic -store DIR get_evidence < lookup.json
```

Example `diff.json` for two annual Barcelona traffic gauge inventories, with the local IDs substituted.

```json
{
  "before_snapshot_id": "<2024_aforament_descripcio.csv snapshot ID>",
  "after_snapshot_id": "<2025_aforament_descripcio.csv snapshot ID>",
  "key_columns": ["Id_aforament"],
  "trim_key_space": true
}
```

The result reports both source digests, changes in columns, full and accepted row counts, and whether the index bytes and processing match. A change to the period, URL, distribution ID or filename is classified as `different_editions`. Changed bytes at the same distribution are a `same_distribution_revision`. Neither classification establishes why a record changed. The evidence receipt retains the two complete manifests.

| Mode | Interpretation |
| --- | --- |
| `keyed` | Explicit keys, or the same declared keys in both pack profiles. Added and removed rows have unmatched keys. Modified and unchanged rows compare shared columns by name. |
| `multiset` | Full projected rows with identical column sets, aligned by name. Repeated rows count separately. A value change gives one removal and one addition. |
| `manifest` | Row comparison is unavailable for aggregate indexes, place directories, incompatible parsers or column sets that differ without keys. |

Use up to 16 distinct key columns. Empty or duplicate key tuples on either side fail with `ambiguous_key`. Set `multiset: true` or pass an empty key array to ignore declared keys. Keys require a compatible table on each side. Projection follows `query_data`, including the distinction between public columns and excluded attributes. Null, absent and empty JSON cells share the empty string representation. Leading zeroes, case, punctuation, numeric spellings and spaces are significant. Only `trim_key_space: true` trims surrounding whitespace in key fields before uniqueness checks and comparison.

Examples are deterministic, with up to three per change type. Row numbers count projected records from one, excluding the header. Keys longer than 256 bytes are omitted from examples. Modified examples list changed shared fields. Projected cells for keyed comparisons are limited to 128 MiB per side.

The pinned 2024 and 2025 inventories contained 838 and 881 records respectively. Some 2024 IDs carried leading spaces. A separate CSV comparison confirmed both outcomes.

| Key handling | Added | Removed | Modified | Unchanged |
| --- | ---: | ---: | ---: | ---: |
| Literal | 636 | 593 | 127 | 118 |
| Trim surrounding whitespace | 55 | 12 | 507 | 319 |

These are record differences across editions. They cannot establish installations or removals of physical sensors.

## Move a receipt between local stores

```sh
civic -store DIR export_evidence -out FILE < lookup.json
civic -store NEW_DIR import_evidence -archive FILE
civic -store NEW_DIR get_evidence < lookup.json
```

These commands are CLI only. Supply a new archive filename and a new store path with an existing parent directory. Export will never overwrite a file. Restore builds a private sibling directory and publishes the store only after verification. The new store contains exactly the snapshots needed by the receipt, including dependencies. Keep the ZIP private. It includes **complete original inputs**, which may contain fields excluded from query output. Check publisher rights and data sensitivity before any transfer.

The `civic-evidence/v1` ZIP holds `bundle.json`, `receipt.json` and the content-addressed snapshots under `store/`. The summary records the evidence ID, result digest, canonical JSON receipt digest and sorted snapshot IDs. Restore checks entry names, file types, limits, source and index digests, and manifest identities. It reruns `get_evidence` offline and requires byte-for-byte agreement with the receipt and source list. Use a compatible engine version. The format does not sign the archive. Compare the summary with a trusted, separately obtained copy to verify its origin.

Limits are 16 distinct snapshots, 1 GiB total uncompressed, 8 MiB per receipt, 64 KiB per manifest, 128 MiB per source and 96 MiB per index.

## Local integration test

With the audited Barcelona gauge editions installed, set `CIVIC_VERSION_STORE` to their store. To also exercise a multi-source replay, set `CIVIC_VERSION_JOIN` to a local `join_sources` request JSON file whose inputs are in that store. The test removes its own temporary copies.

```sh
go test ./internal/bundle -run TestBarcelona -count=1 -v
```
