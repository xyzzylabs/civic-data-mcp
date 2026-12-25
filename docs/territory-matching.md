# Matching territorial keys across publishers

Use [audit_equivalence](semantics.md) with `verify:true` to check geographic overlap in saved samples. The result describes observed keys only. A matching municipality key says nothing about the measurement, reference date, spatial coverage within that municipality or boundary changes since publication.

## Interpret sample evidence

The reader picks one administrative level for each page, preferring municipality, then comarca, then province. It searches complete field names and prefers codes over labels at the chosen level. Selection stays fixed across rows. The reader counts distinct keys and unresolved rows separately. It never uses an organization code such as `CODI_ENS`, a postal code or an unscoped neighbourhood number as a municipality. The existing `common_entity_codes` statistic describes AOC entities separately.

| Basis | How to read the result |
|---|---|
| `raw_codes` | Exact textual codes in the same recognized format. Width and leading zeroes are significant. French commune codes stay separate from Spanish municipality codes. |
| `name_hints` | A weak match on normalized place names. Case, punctuation and selected accents are folded. Different places can share a name and a single place can have several names. |
| `verified_municipality_codes` | Each retained five- or six-digit key resolves in the supplied Catalan boundary edition. A six-digit key must match in full. |

`same_keys`, `overlapping_keys` and `disjoint_keys` refer to sets in the sampled pages. For `partial_keys`, read `common_keys` alongside the unresolved row counts. A missing field gives `unknown`. Unusable values, conflicting encodings or incompatible geographic levels and formats give `unresolved`, `ambiguous`, `different_levels` or `different_systems`. For these statuses a zero in `common_keys` carries no evidence of disjoint coverage. No row values appear in the response.

## Resolve INE and six-digit municipal codes

Select a single compatible edition of the municipal boundary tables used by [spatial joins](portal-joins.md). The optional `territory_table_ids` input takes 1–16 distinct local table IDs. The engine validates the pinned source bytes, polygons and unique municipality prefixes before using them. Five-digit codes resolve through the index. The engine never truncates an unrecognized sixth digit or pads a damaged identifier. Numeric sample values and missing codes stay unresolved.

To inspect two catalog entries, set `store`, `catalog`, `left` and `right` to their local values. Set `boundaries` to a JSON array of boundary table IDs in that store. Supply the directory IDs in the request as well when publisher attribution is needed.

```bash
jq -n --arg catalog "$catalog" --arg left "$left" --arg right "$right" \
  --argjson ids "$boundaries" \
  '{catalog_id:$catalog,left_id:$left,right_id:$right,verify:true,territory_table_ids:$ids}' |
  bin/civic -store "$store" audit_equivalence | jq '.rows[].territory'
```

[Reviewed table mappings](indicators.md) use exact territory keys by default. For municipal mappings, supply `territory_table_ids` in either `audit_equivalence` or `compare_territories` to resolve the keys before comparison. The supported level aliases are `municipality`, `municipi`, `municipio` and `commune`. The operator must first establish that both mapped columns use Catalan municipal codes and the chosen boundary edition is suitable. Unknown keys and two spellings of a municipality within one mapped series fail validation. A name match never authorizes a numeric comparison. Confirm that comparison windows and the reporting populations agree independently.
