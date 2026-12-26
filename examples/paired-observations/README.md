# Paired synthetic observations

Read two consecutive flag observations for each member of a fixed roster. Use Python 3.11+ and pass the absolute path to a trusted [temporal audit](../../docs/temporal-audit.md) executable. Run from the checkout root.

```bash
cli="$PWD/bin/0.57.0/civic-temporal-audit"
examples/paired-observations/check.py "$cli"
python3 -B examples/paired-observations/test_control.py "$cli" -v
```

The example reuses the [roster control](../roster-control/README.md) classifier, input pins and independent aggregate checks. It only reads the pinned synthetic [roster](../../cmd/civic-temporal-audit/testdata/roster.txt), [rows](../../cmd/civic-temporal-audit/testdata/rows.txt) and [baseline report](../../cmd/civic-temporal-audit/testdata/expected.json). Each case runs the CLI over all three bins in `[10000, 12700)` and checks every bin. The projection uses snapshot Unix seconds in `[10000, 10900)` and `[10900, 11800)`.

The single stdout object has schema `civic_paired/v1`. Its ordered `cases` contain the four fields below and `audit_sha256`, the lowercase SHA-256 of that case's complete CLI stdout, including the final newline. Failure exits nonzero without a partial result.

| id | roster | before | after |
| --- | --- | --- | --- |
| baseline | `ABCDEFGH` | `?10?????` | `?0??????` |
| duplicate_row | `ABCDEFGH` | `?10?????` | `?0??????` |
| without_a | `BCDEFGH` | `10?????` | `0??????` |

Read each string in its own roster order. A recent row has device age from 0 to 900 seconds inclusive. `1` means at least one recent row has a positive flag. `0` means there is recent evidence and no recent positive flag. `?` means no recent evidence, including absent, stale-only and uncertain records. No flag carries forward.

The duplicate appends B's first row. The smaller roster drops A, whose rows lie outside the window. The strings come from the synthetic rows. Aggregate counts alone cannot recover individual positions. These symbols describe only the supplied observations.
