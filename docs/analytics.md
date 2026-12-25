# Analyze a verified table

Use a [pinned CSV or flat Parquet file](scaling.md#read-and-write-parquet). These four offline tools accept the same JSON over CLI and MCP. They are available in the full `all`, `geo` and `research` profiles and in the independent [analytics provider](../cmd/civic-analytics/) for the [universal host](modules.md#add-a-provider).

| Tool | Purpose | Output row |
| --- | --- | --- |
| `analyze_table` | Describe a measurement or its relationship to another field | One summary per group |
| `pivot_table` | Cross-tabulate two fields, with optional row shares | One row label and its ordered cells |
| `compare_groups` | Compare territories, periods or categories | Two values, their counts and changes per group |
| `analyze_series` | Find gaps, distributional outliers, temporal patterns and a linear trend | One period, including empty periods |

## Select inputs

Set `store` to your store, `id` to a table ID, `value` to a numeric measurement and `area` to the geographic key column. Choose fields from the actual import. All commands below use the full distribution and jq. Use the same column names over MCP.

```bash
jq -n --arg id "$id" --arg field "$value" --arg area "$area" \
  '{table_id:$id,value:$field,group_by:[$area],percentiles:[10,90]}' |
  bin/civic -store "$store" analyze_table
```

- Supply one `table_id` or 2–16 ordered `table_ids` for compatible partitions. The [scanner](../internal/core/tables/stream_csv.go) checks the selected projection, file hashes, column compatibility and scan limits. Confirm that partition rows are disjoint. The tools only see the projected fields.
- `filters` accepts up to eight exact text matches. Up to four `group_by` fields preserve raw identifiers and leading zeros. Keys are sorted lexically, with missing or whitespace-only keys excluded. Broad numeric or semantic equivalence between identifiers is never inferred.
- Numeric inputs accept plain signed decimals with an integer part, up to 38 digits overall and 18 fractional digits. Whitespace is trimmed. Empty text and Parquet nulls are missing. Use `missing_values` to designate up to 16 additional exact raw numeric sentinels. Non-numeric cells, exponents and decimal commas count as invalid. Valid zeros contribute to all calculations.
- Descriptive statistics use binary64 arithmetic. Check publisher definitions, units and rounding. For exact decimal totals, use [aggregate_table](table-analytics.md#count-or-summarize).
- `selected_rows` includes rows with unusable measurements. Adding `filtered_rows`, `missing_key_rows`, `outside_rows` and `invalid_time_rows` reconciles the source row count in `scope`. Within a numeric group, `valid + invalid + missing` equals `rows`. `zeros` is a subset of valid measurements.

## Distributions and correlations

`analyze_table` returns the mean, median, extrema and sample standard deviation (divisor n − 1). The default percentiles are 5, 25, 75 and 95. Provide up to 16 distinct levels between 0 and 100. Type-7 quantiles interpolate adjacent sorted observations at zero-based index (n − 1) × p / 100.

Supply `correlate_with` for Pearson correlation with a second measurement. Check `pair_count` for the number of jointly valid rows. Univariate statistics still use every valid primary value. Correlation is null with fewer than two pairs or a constant variable. Outliers, sampling and confounding can all affect this statistic.

## Pivots and measures

Set `category` to a second field. For a distribution of records across categories in each territory, use counts.

```bash
jq -n --arg id "$id" --arg area "$area" --arg category "$category" \
  '{table_id:$id,row:$area,column:$category,metric:"rows",row_share:true}' |
  bin/civic -store "$store" pivot_table
```

A missing combination has zero rows and a null value. `row_share:true` computes percentages for counts and nonnegative sums. Shares require a positive row total and complete numeric observations in the occupied cells.

Pivots, comparisons and series accept four `metric` choices.

| Metric | Required fields | Calculation |
| --- | --- | --- |
| `rows` | Omit `value` | Number of matching records |
| `mean` (default) | `value` | Arithmetic mean of valid values |
| `sum` | `value`, `additive:true` | Sum of valid values |
| `rate` | `value`, `denominator`, `additive:true` | Sum of numerators divided by sum of denominators on complete pairs |

Only declare additivity after checking that values can be combined and totals do not overlap components. Numeric category codes are labels. A rate excludes pairs with a negative denominator or invalid numeric cells, then pairs with missing cells. A zero denominator total produces null. Counts refer to pairs and `zeros` counts zero numerators among valid pairs. No tool fills missing values with zero.

## Compare territories or periods

Set `base` and `other` to two exact area codes. For multiple breakdowns add `group_by` fields shared by both populations.

```bash
jq -n --arg id "$id" --arg field "$value" --arg area "$area" --arg a "$base" --arg b "$other" \
  '{table_id:$id,value:$field,baseline:{($area):$a},comparison:{($area):$b}}' |
  bin/civic -store "$store" compare_groups
```

For time comparisons, set `time` to the date or timestamp column and supply `baseline_window` and `comparison_window`. Each object requires `start` inclusive and `end` exclusive. Use `group_by` to compare each area with itself across periods. Both windows and exact filters can be combined. Cohorts must differ on a common exact field or use disjoint windows. Calendar labels must fit entirely inside a selected window.

`difference` equals comparison minus baseline. `percent_change` divides that difference by the signed baseline and multiplies by 100. A zero baseline yields a null percentage. Groups present in only one cohort remain visible with a null difference.

## Trends, seasons and gaps

Set `timestamp` to a time column, `zone` to the documented source clock, and `start` and `end` to whole-day boundaries. This request produces daily summaries and a day-of-week profile.

```bash
jq -n --arg id "$id" --arg field "$value" --arg time "$timestamp" --arg zone "$zone" \
  --arg start "$start" --arg end "$end" \
  '{table_id:$id,value:$field,time:$time,timezone:$zone,grain:"day",season:"weekday",start:$start,end:$end}' |
  bin/civic -store "$store" analyze_series
```

- Grains are `hour`, `day`, `month` and `year`. Omit both bounds to span the first through last usable time label, including periods whose values are missing. Explicit bounds must align to the grain and use an exclusive end. The grid preserves missing periods, leap days and clock changes.
- Both temporal tools accept ISO years, months, dates and RFC3339 timestamps. Local timestamps use `YYYY-MM-DDThh:mm:ss`, a space separator or `YYYYMMDDhhmmss`. Supply `UTC` or `Europe/Madrid` for local timestamps. Explicit instants are grouped in the selected zone, defaulting to UTC. The engine excludes ambiguous or nonexistent local times, unknown offsets and calendar labels too coarse for the requested grain. Check `invalid_time_rows` before interpreting gaps.
- `analysis` covers the entire result, independent of pagination. `gap_periods` includes empty periods and periods with no computable measurement. `empty_periods` counts only those without a selected row. A period containing one valid row can still have incomplete coverage.
- Ordinary least squares regresses observed period values on zero-based bucket ordinals. Gaps retain their elapsed slots. The slope is per bucket. At least two observed values are required. Constant outcomes have no defined R².
- Optional `season` groups by local `hour`, `weekday` or `month` when the grain permits. Each observed bucket gets equal weight. Review the counts to distinguish repeated seasons from a single observation.
- With at least eight observed buckets, values strictly outside Q1 − 1.5 × IQR and Q3 + 1.5 × IQR receive an anomaly flag. When the IQR is zero, every departure from the common quartile is flagged. This descriptive screen does not adjust for trend or seasonality.

## Limits and verification

Follow `next_offset` with the original request to get another page. Default and maximum page size are 20. Results include the normalized request and verified input pins. `result_sha256` hashes the compact Go JSON response before adding the digest field. The reader rescans inputs for every page.

Group labels are limited to 256 bytes each. A request can produce up to 20,000 groups, pivot rows or periods including gaps. Pivots support 64 columns and 100,000 occupied cells. Exact quantiles retain at most five million numeric samples. A response is limited to 512 KiB. Reduce the limit or projection if necessary.

Run `go test -count=1 ./internal/analytics` for schema and digest checks, CSV and Parquet parity, group comparisons, rates, nulls, outliers, leap days and DST transitions.
