# Read methodology from publisher metadata

Use `semantic_catalog` to see which methods a publisher mentions in its dataset and column descriptions. The tool reads [saved source directories](sourcedir.md) offline. It follows no links and fetches no publications. A mention gives you a place to start checking a definition. Only a reviewed [indicator mapping](indicators.md) can authorize a new measurement contract.

## Find sources with method evidence

Set `store` to the local store and `directories` to a JSON array of up to 24 directory IDs from `list_directories`. Pass the same JSON object to the MCP tool or the CLI.

```bash
jq -n --argjson dirs "$directories" \
  '{directory_ids:$dirs,documentation_axis:"method"}' |
  bin/civic -store "$store" semantic_catalog |
  jq '{inventory:.inventory.documentation,
       sources:[.rows[]|{dataset_id,title,documentation}]}'
```

Include `catalog_id` to link a [saved catalog](semantics.md#check-a-saved-portal-catalog) to the same documents. This requires matching host, identifier and capture day. Filter by `documentation_status` to distinguish `unlinked`, `no_text`, `no_hints` and `hints`. A missing hint can mean the publisher used unfamiliar wording. The inventory includes all sources before filtering. Each axis total includes individual hints, including competing values.

## Interpret the evidence

Read `documentation.hints` for dataset context. Read `documentation.column_hints` by exact column name for individual measures. The axis filter searches both scopes. A phrase about one column stays with that column.

| Axis | What the publisher mentions | What still needs checking |
| --- | --- | --- |
| `method` | Survey, census, register, monitoring station or model | Edition, selection rules, sample and weights |
| `operation` | Mean, weighted mean, sum, count or another statistic | Formula, grouping keys and missing values |
| `grain` | Observation or aggregation period | Timestamp convention, timezone and completeness |
| `scope` | Territorial level | Identifiers, boundary vintage and population covered |
| `quality` | Validation, provisional results or statistical confidentiality | Actual row status, disclosure thresholds and suppressed cells |
| `denominator` | Absolute, per capita, per household or another basis | Reference population and reference date |

The [phrase list](../internal/indicators/doc_hints_rules.go) covers selected Catalan, Spanish, English and French expressions. The [matcher](../internal/indicators/doc_hints.go) folds case and common accents, prefers the longest phrase at each position and skips URLs. It recognizes some isolated operation labels. It drops questions and sentences with recognized negation, uncertainty or instructions, with a specific exception for explicit statistical suppression. These rules can miss paraphrases or match a reference to another dataset.

Within a scope the matcher retains the first example of each distinct value up to two per axis. It marks both `ambiguous` when they differ. Several methods or periods can legitimately coexist. Check `limited` before drawing conclusions. A source may have incomplete descriptions, including when extraction exceeds 256 text fields or 64 KiB of normalized text. More than 96 column hints causes the whole column result to be withheld.

In [`audit_equivalence`](semantics.md), inspect `rows[].documentation.axes` for dataset evidence on both sides. A `shared_hints` result can include one-sided axes. Matching terminology alone cannot establish equal definitions, convert units or prove that values agree.

## Verify the citation

Locate the saved document with `directory_id`, `document_url`, `access_date` and `document_sha256`. Select the record by dataset ID and `record_sha256`. Rebuild its normalized fields with [`sourcedir.Entries`](../internal/sourcedir). Match `field`, column name where applicable and `text_sha256` against the entire cleaned UTF-8 field. The zero-based byte range `[start_byte,end_byte)` identifies the phrase in that field after markup and whitespace normalization. Raw JSON offsets differ. Tool results omit the prose.

To check the citations in every saved document and the known cases present in the store, run the offline tests.

```sh
CIVIC_DIRECTORY_STORE="$store" go test -v -count=1 -run '^TestDocHints' ./internal/indicators
```

The regression checks include [Catalonia's air monitoring network](https://analisi.transparenciacatalunya.cat/d/tasf-thgu), where hourly observations and the update schedule must stay separate, and [municipal waste](https://analisi.transparenciacatalunya.cat/d/69zu-w48s), where absolute and per-capita figures coexist. Both checks use publisher metadata accessed on 2026-12-23. The tests never retrieve missing documents.
