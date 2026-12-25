# Screen time series for potential external factors

`find_factors` measures associations between changes in a target indicator and a set of candidate series. It reports uncertainty about coverage and shared inputs alongside the ranking. A high correlation does not establish a cause, a predictive relationship or independent evidence.

The full distribution includes this offline reader in the `all`, `geo` and `research` profiles. The [universal host](modules.md#add-a-provider) can use the `factors` provider alone. Both CLI and MCP accept the same request.

## Select comparable inputs

Use [discovery](explore.md) and [table previews](explore.md#inspect-a-match) to choose [pinned CSV or flat Parquet tables](scaling.md#read-and-write-parquet) in the same store. Choose the geography, population, units, clock and window before inspecting the ranking. Apply separate `filters` to each input when field names or territory codes differ. The reader aligns time only. It cannot verify that a municipality code or measurement definition means the same thing across files.

Each input takes a `table_id`, a visible `time` column and one aggregation rule.

| Metric | Selection | Period value |
| --- | --- | --- |
| `mean` (default) | Numeric `value` | Mean of observed numeric values |
| `sum` | Numeric `value` and `additive:true` | Total across disjoint, additive records. A missing or invalid cell makes that period unknown. |
| `rows` | Omit `value` | Count of selected rows. A period without records stays unknown. |

For a candidate mean, omit `value` to screen several fields automatically. This excludes the time field, filter keys and likely identifier, date, location and status fields. Remaining fields need at least one valid numeric cell and no invalid cells in the selected window. Inspect `excluded_fields` for rejected fields. Explicitly select a field to override detection. Check that numeric codes are meaningful measurements before interpreting their aggregates.

The [analytics numeric rules](analytics.md#select-inputs) apply. Up to eight exact raw text filters and 16 extra `missing_values` tokens can be supplied per input. Zero is observed unless explicitly designated missing.

## Form a request

To check whether two public feeds have similar reporting patterns, set `hourly` to the ID of an hourly report-count table with columns `timestamp` and `records`. Set `traffic` to a pinned TRAMS table with the original `data` timestamp column. This diagnostic assumes Europe/Madrid for these unzoned timestamps. It measures reporting volume and cannot establish travel times or congestion.

```bash
jq -n --arg a "$hourly" --arg b "$traffic" '{
  target:{table_id:$a,time:"timestamp",value:"records"},
  candidates:[{table_id:$b,time:"data",metric:"rows"}],
  timezone:"Europe/Madrid",grain:"hour",
  start:"2024-05-01",end:"2024-06-01",lags:[-1,0,1]
}' | bin/civic -store "$store" find_factors
```

All inputs use one explicit calendar, `UTC` or `Europe/Madrid`. Supply aligned `start` inclusive and `end` exclusive. Use `hour`, `day`, `month` or `year`. The [time parser](analytics.md#trends-seasons-and-gaps) preserves distinct offset-qualified instants at clock changes and excludes ambiguous wall times. Daily and coarser bins follow the calendar. Half-open windows apply before shifting.

## Interpret the results

The target uses first differences between adjacent observed periods. The default `basis:"changes"` also differences each candidate. Choose `basis:"levels"` to compare a target change with a candidate value. Each aligned period contributes at most one pair. No differences bridge gaps. The reader does not impute observations or read extra periods outside the window to fill lags.

- At lag `k`, the target change ending at period `t` is compared with the candidate at `t − k`. Positive values place the candidate earlier. Negative values are unranked controls using later observations. The default is `[0]`.
- Each row gives the signed Pearson correlation, `pairs`, `possible_pairs` before missingness, and the first and last paired target periods when available. `min_pairs` defaults to 12 and must be at least three. Insufficient pairs or constant values yield a null correlation and a diagnostic status.
- The zero-based `candidate` index identifies the input and pin. The reader rejects duplicate series. Identical bytes, dataset IDs or URLs shared with the target exclude a series from ranking. A shared URL host alone raises a warning. Different pins may still reuse the same underlying observations.
- Ranked rows use decreasing absolute correlation, then decreasing pair count and stable input order. Unranked rows follow. Check the total number of fields and lags screened, unequal coverage and negative-lag controls. The reader provides no multiple-testing, autocorrelation or seasonality adjustment. Shared publication schedules can produce strong correlations.
- `target` and `candidates` report the verified table pins, filtered, invalid-time and outside-window counts and individual field coverage. `result_sha256` hashes the compact Go response before adding the digest.

## Limits and checks

Use one target, 1–8 candidate inputs, up to 16 candidate fields in total and 1–12 distinct lags from −168 to 168. Automatic screening accepts up to 64 visible columns and 16 potential measurements per input before numeric checks. Queries span up to 20,000 periods and 10 million input rows across all scans. Each page contains at most 20 results and 512 KiB. Repeat the request with `offset` set to `next_offset` to rescan for another page.

Run `go test -count=1 ./internal/factors ./internal/analytics` for lag direction, time changes, missing values, constant fields, duplicate inputs, pin verification, CSV and Parquet checks.
